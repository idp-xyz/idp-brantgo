package application

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/commitment"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/purchaseorderdoc"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The paper a supplier is sent with a purchase order (S8 round 2; api/commitment_document.go):
// purchase.commitment.document.generate and the audited read purchase.commitment.document.get.
//
// Generation follows TRD's order.document.generate. Before PUR's transaction — after the ledger authorized the command
// and found no stored result for its key — Prepare:
//
//  1. reads the commitment, its draft and its documents and runs the checks the transaction will run (visibility,
//     Documentable, no document of the revision in the language), so a refusal costs no number;
//  2. for a commitment that is not issued yet, reads the draft's facts and prepares it again, as the issue does: a paper
//     that could not be issued now is not made, because it leaves the house before anybody records that it was sent;
//  3. reads what the document prints that the sealed one names by reference only: POL's template, which must be in
//     force, the company's own profile in force and the terms of payment and of trade at the revisions bound; PTY's name
//     and address of the supplier at its latest confirmed revision; CAT's names of the goods, and the supplier's code of
//     an item whose supply condition states none;
//  4. prepares the document (purchaseorderdoc.Prepare: everything but the number and the days);
//  5. has POL issue the number for the commitment (number.issue as the acting actor, NumberIssue v1, R48; document type
//     purchase_order, business reference the commitment ID). It is the purchase order's own number:
//     purchase.commitment.issue asks for it with the same type and reference, and POL gives a reference the number it
//     has, so the two commands get one number whichever runs first, and so does every later revision's document. The
//     days are counted in the time zone of the sequence revision that issued it.
//
// In the transaction: the commitment FOR UPDATE and the draft's demand allocation roots (lockCommitment), the authority
// guard (the ledger's Authorize); the same checks on what is locked; POL's ConfigGuard of the template and the company
// profile at the content hashes read before (REFERENCE_STALE), with the draft's own guards for a commitment that is not
// issued; then the document with its bytes and commit evidence. The commitment does not move.

// documentCommand runs purchase.commitment.document.generate.
type documentCommand struct {
	s        Service
	cmd      api.GenerateCommitmentDocument
	f        recheck
	plan     *purchaseorderdoc.Plan
	language string
	number   purchaseorderdoc.Issued
	guards   map[draft.ConfigKey]draft.Use // the template and the company profile
	printed  []purchaseorderdoc.Entry      // the facts of other contexts the document prints
	l        locked
	records  []purchaseorderdoc.Record
}

// admit runs the checks of a generation before anything upstream: visibility, the draft's integrity, the decider's
// qualification and Documentable.
func (h *documentCommand) admit(ctx context.Context, exec bentopg.Executor, d authorization.Decision, l locked, now time.Time) error {
	cd, err := commitmentDraft(ctx, d, l)
	if err != nil {
		return err
	}
	ok, err := h.s.qualified(ctx, exec, l.c)
	if err != nil {
		return err
	}
	return l.c.Documentable(h.cmd.Revision, cd, now, ok)
}

func (h *documentCommand) template() polapi.ConfigRef {
	return polapi.ConfigRef{Kind: polapi.KindPurchaseOrderDocumentTemplate, ConfigID: h.cmd.TemplateRef.ID, Revision: h.cmd.TemplateRef.Revision}
}

func (h *documentCommand) Prepare(ctx context.Context) error {
	*h = documentCommand{s: h.s, cmd: h.cmd, guards: map[draft.ConfigKey]draft.Use{}}
	now := h.s.Clock.Now()
	var l locked
	var records []purchaseorderdoc.Record
	var sc kernel.Scope
	err := h.s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		var err error
		sc = scope(ctx)
		if l, err = holdCommitment(ctx, exec, h.cmd.CommitmentID, true, postgres.NoLock); err != nil {
			return err
		}
		if err = h.admit(ctx, exec, d, l, now); err != nil {
			return err
		}
		records, err = postgres.CommitmentDocuments(ctx, exec, sc, h.cmd.CommitmentID)
		return err
	})
	if err != nil {
		return err
	}
	t, err := h.readTemplate(ctx, now)
	if err != nil {
		return err
	}
	h.language = t.Language
	if err = purchaseorderdoc.Free(records, h.cmd.Revision, h.language); err != nil {
		return err
	}
	if l.c.Status == commitment.StatusApproved {
		if h.f, err = h.s.recheckFacts(ctx, l.dr, now); err != nil {
			return err
		}
		if _, err = h.s.recompute(sc, l.dr, h.f, l.roots, now); err != nil {
			return err
		}
	}
	doc, err := l.c.Document(l.dr)
	if err != nil {
		return kernel.Reject(kernel.CodeReferenceInvalid, "/args/commitment_id", "The stored revision is not intact")
	}
	facts, err := h.facts(ctx, sc.Company, doc, now)
	if err != nil {
		return err
	}
	if h.cmd.Revision > 1 {
		facts.Before = purchaseorderdoc.Before{Day: purchaseorderdoc.DayBefore(records, h.cmd.Revision, h.language), At: l.c.CameIntoForce(h.cmd.Revision - 1)}
	}
	if h.plan, err = purchaseorderdoc.Prepare(purchaseorderdoc.Subject{CommitmentID: l.c.ID, Revision: l.c.Revision, Hash: l.c.RevisionHash(), Document: doc},
		t, facts, now); err != nil {
		return moved(err, "/template", "/args/template_ref")
	}
	issued, err := h.s.Upstream.Numbers.IssueNumber(ctx, polapi.IssueNumber{IdempotencyKey: numberKey(api.CommandGenerateCommitmentDocument, h.cmd.IdempotencyKey),
		DocumentType: polapi.DocumentTypePurchaseOrder, BusinessRef: l.c.ID})
	if err != nil {
		return polapi.AtDocument(err, "/args/commitment_id")
	}
	rule, err := h.s.Upstream.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{issued.Sequence}, now)
	if err != nil {
		return err
	}
	ns := rule[issued.Sequence].Data.NumberSequence
	if ns == nil {
		return errors.New("pur: POL does not say which rule issued the number " + issued.ObjectID)
	}
	h.number = purchaseorderdoc.Issued{Number: issued.ObjectID, Sequence: docRef(issued.Sequence), TimeZone: ns.TimeZone}
	return nil
}

// readTemplate reads the template the command names, which must be in force at instant at, and keeps it for the guard.
func (h *documentCommand) readTemplate(ctx context.Context, at time.Time) (purchaseorderdoc.Template, error) {
	const path = "/args/template_ref"
	var t purchaseorderdoc.Template
	ref := h.template()
	got, err := h.s.Upstream.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{ref}, at)
	if err != nil {
		return t, err
	}
	r, ok := got[ref]
	if !ok || r.Data.PurchaseOrderDocumentTemplate == nil {
		return t, kernel.Reject(kernel.CodeReferenceInvalid, path, "No such purchase order document template")
	}
	if err = r.Check(path); err != nil {
		return t, err
	}
	x := r.Data.PurchaseOrderDocumentTemplate
	h.guards[configKey(ref)] = draft.Use{Path: path, ContentHash: r.ContentHash}
	return purchaseorderdoc.Template{Ref: docRef(ref), ContentHash: r.ContentHash, Language: x.Language, RendererVersion: x.RendererVersion, Title: x.Title,
		Sections: slices.Clone(x.Sections), Clauses: slices.Clone(x.Clauses), FooterNote: x.FooterNote}, nil
}

// facts reads, each owner in a transaction of its own and before PUR's, what the document of company's purchase doc prints
// that doc names by reference only.
func (h *documentCommand) facts(ctx context.Context, company kernel.CompanyID, doc draft.Document, at time.Time) (purchaseorderdoc.Facts, error) {
	var f purchaseorderdoc.Facts
	up := h.s.Upstream
	profile, err := up.Configs.ConfigAt(ctx, polapi.ConfigAtQuery{Kind: polapi.KindCompanyProfile, ConfigID: string(company), At: at})
	if err != nil {
		return f, err
	}
	p := profile.Data.CompanyProfile
	if profile.Code != "" || p == nil {
		return f, kernel.Reject(kernel.CodeReferenceInvalid, "/buyer", "The company has no profile in force to say who buys; publish one")
	}
	h.guards[configKey(profile.Ref)] = draft.Use{Path: "/buyer", ContentHash: profile.ContentHash}
	f.Buyer = purchaseorderdoc.Buyer{Ref: docRef(profile.Ref), LegalName: p.LegalName, RegistrationNo: p.RegistrationNo, Country: p.Country, Address: p.Address}

	pay := polapi.ConfigRef{Kind: doc.PaymentTermsRef.Kind, ConfigID: doc.PaymentTermsRef.ID, Revision: doc.PaymentTermsRef.Revision}
	trade := polapi.ConfigRef{Kind: doc.TradeTermsRef.Kind, ConfigID: doc.TradeTermsRef.ID, Revision: doc.TradeTermsRef.Revision}
	terms, err := up.Configs.ResolveConfigs(ctx, []polapi.ConfigRef{pay, trade}, at) // as bound, whatever their state is now
	if err != nil {
		return f, err
	}
	if x := terms[pay].Data.PaymentTerms; x != nil {
		f.PaymentTerms = purchaseorderdoc.PaymentTerms{Ref: doc.PaymentTermsRef, DayBasis: x.DayBasis}
		for _, s := range x.Stages {
			f.PaymentTerms.Stages = append(f.PaymentTerms.Stages, purchaseorderdoc.Stage{Percent: s.Percent, Trigger: s.Trigger, Days: s.Days, Instrument: s.Instrument})
		}
	}
	if x := terms[trade].Data.TradeTerms; x != nil {
		f.TradeTerms = purchaseorderdoc.TradeTerms{Ref: doc.TradeTermsRef, Incoterm: x.Incoterm, Edition: x.Edition, NamedPlace: x.NamedPlace,
			ResponsibilityNote: x.ResponsibilityNote}
	}
	h.printed = append(h.printed, purchaseorderdoc.Entry{Name: "pol:" + purchaseorderdoc.RefText(doc.PaymentTermsRef), Value: "bound/" + terms[pay].ContentHash},
		purchaseorderdoc.Entry{Name: "pol:" + purchaseorderdoc.RefText(doc.TradeTermsRef), Value: "bound/" + terms[trade].ContentHash})

	party, err := up.Parties.GetParty(ctx, doc.Supplier.PartyID)
	if err != nil {
		return f, factErr(err, "/supplier")
	}
	f.Supplier = supplierOf(party)
	h.printed = append(h.printed, purchaseorderdoc.Entry{Name: "pty:party:" + party.PartyID + "@" + itoa(f.Supplier.Revision), Value: "confirmed"})

	f.Names, f.SupplierCodes = map[draft.DocSku]string{}, map[string]string{}
	for i, l := range doc.Lines {
		if _, done := f.Names[l.Sku]; !done {
			sku, err := up.Skus.GetSku(ctx, l.Sku.SkuID)
			if err != nil {
				return f, factErr(err, "/lines/"+itoa(int64(i))+"/sku")
			}
			j := slices.IndexFunc(sku.Revisions, func(x catapi.SpecRevision) bool { return x.Revision == l.Sku.SpecRevision })
			if j < 0 {
				return f, kernel.Reject(kernel.CodeReferenceInvalid, "/lines/"+itoa(int64(i))+"/sku", "The specification revision is unknown")
			}
			f.Names[l.Sku] = sku.Revisions[j].Name
			h.printed = append(h.printed, purchaseorderdoc.Entry{Name: "cat:sku:" + l.Sku.SkuID + "@" + itoa(l.Sku.SpecRevision), Value: "bound"})
		}
		if _, done := f.SupplierCodes[l.Sku.SkuID]; l.SupplierItemCode != "" || done || up.Codes == nil {
			continue
		}
		page, err := up.Codes.ListItemCodeMappings(ctx, catapi.ItemCodeMappingQuery{PartyID: doc.Supplier.PartyID, SkuID: l.Sku.SkuID, Status: "active", Limit: 100})
		if err != nil {
			return f, factErr(err, "/lines/"+itoa(int64(i))+"/supplier_item_code")
		}
		f.SupplierCodes[l.Sku.SkuID] = supplierCode(page, l.Sku.SkuID)
	}
	return f, nil
}

// supplierOf is what the paper says of a supplier: its name at the latest confirmed revision — never a draft's — and its
// address, the one it sells from when it states one.
func supplierOf(p ptyapi.PartyView) purchaseorderdoc.Supplier {
	out := purchaseorderdoc.Supplier{PartyID: p.PartyID}
	i := slices.IndexFunc(p.Revisions, func(x ptyapi.PartyRevision) bool { return x.Revision == p.Revision })
	if i < 0 {
		return out
	}
	r := p.Revisions[i]
	out.Revision, out.Name = r.Revision, r.Name
	order := []string{ptyapi.AddressSeller, ptyapi.AddressShipper, ptyapi.AddressBilling, ptyapi.AddressPayee}
	rank := func(a ptyapi.Address) int {
		if j := slices.Index(order, a.Role); j >= 0 {
			return j
		}
		return len(order)
	}
	if len(r.Addresses) > 0 {
		a := slices.MinFunc(r.Addresses, func(a, b ptyapi.Address) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.AddressID, b.AddressID))
		})
		out.Address, out.Country = a.Address, a.Country
	}
	return out
}

// supplierCode is the supplier's code of a SKU as CAT's published mappings hold it, "" when there is none, or several:
// which of them the supplier would read is not known.
func supplierCode(page catapi.ItemCodeMappingPage, skuID string) string {
	code := ""
	for _, m := range page.Mappings {
		if m.ActiveSku == nil || m.ActiveSku.SkuID != skuID || m.Code.PartyRole != ptyapi.RoleSupplier || m.Code.ExternalCode == code {
			continue
		}
		if code != "" {
			return ""
		}
		code = m.Code.ExternalCode
	}
	return code
}

func docRef(r polapi.ConfigRef) draft.DocRef {
	return draft.DocRef{Kind: r.Kind, ID: r.ConfigID, Revision: r.Revision}
}

func configKey(r polapi.ConfigRef) draft.ConfigKey {
	return draft.ConfigKey{Kind: r.Kind, ID: r.ConfigID, Revision: r.Revision}
}

func (h *documentCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	if h.l, err = lockCommitment(ctx, exec, h.cmd.CommitmentID, true); err != nil || h.l.c == nil {
		return err
	}
	h.records, err = postgres.CommitmentDocuments(ctx, exec, scope(ctx), h.cmd.CommitmentID)
	return err
}

// Apply refuses, in this order: admit's refusals (NOT_FOUND, REFERENCE_INVALID, INVALID_STATE, REFERENCE_STALE for
// another revision than the one in force, and Issuable's for a commitment that is not issued); a revision that has its
// document in the language (BUSINESS_KEY_CONFLICT); for a commitment that is not issued, recompute's and the draft's
// guards'; and the guards of the template and the company profile (POL ConfigGuard: REFERENCE_STALE when they moved).
func (h *documentCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	now := kernel.Instant(h.s.Clock.Now())
	if err := h.admit(ctx, exec, d, h.l, now); err != nil {
		return action.Outcome{}, err
	}
	c := h.l.c
	if err := purchaseorderdoc.Free(h.records, c.Revision, h.language); err != nil {
		return action.Outcome{}, err
	}
	if h.plan == nil {
		return action.Outcome{}, errors.New("pur: the document was not prepared")
	}
	if id, revision, hash := h.plan.Subject(); id != c.ID || revision != c.Revision || hash != c.RevisionHash() {
		return action.Outcome{}, errors.New("pur: the document was prepared for another revision")
	}
	if c.Status == commitment.StatusApproved {
		p, err := h.s.recompute(scope(ctx), h.l.dr, h.f, h.l.roots, now)
		if err != nil {
			return action.Outcome{}, err
		}
		maps.Copy(p.Configs, h.guards)
		if err = h.s.guardDraft(ctx, exec, p, h.l.dr, now); err != nil {
			return action.Outcome{}, err
		}
	} else if err := guardConfigs(ctx, exec, h.guards, now); err != nil {
		return action.Outcome{}, err
	}
	g, err := h.plan.Generate(h.number)
	if err != nil {
		return action.Outcome{}, err
	}
	upstream := []purchaseorderdoc.Entry{{Name: "upstream_checked_at", Value: kernel.FormatTimestamp(now)}}
	for _, k := range configKeys(h.guards) {
		upstream = append(upstream, purchaseorderdoc.Entry{Name: "pol:" + purchaseorderdoc.RefText(draft.DocRef(k)), Value: "in_force/" + h.guards[k].ContentHash})
	}
	r := purchaseorderdoc.Seal(g, d.Actor, d.Epoch, now, api.CommandGenerateCommitmentDocument, h.cmd.IdempotencyKey, append(upstream, h.printed...))
	if err = postgres.InsertCommitmentDocument(ctx, exec, scope(ctx), api.CommandGenerateCommitmentDocument, r); err != nil {
		return action.Outcome{}, err
	}
	out := h.s.commitmentOutcome(c)
	out.Status = api.StatusGenerated
	return out, nil
}

// GenerateCommitmentDocument makes the document of a purchase commitment's revision in force
// (purchase.commitment.document.generate). Human or AI; it publishes no event (no consumer).
func (s Service) GenerateCommitmentDocument(ctx context.Context, cmd api.GenerateCommitmentDocument) (api.CommitmentDocumentReceipt, error) {
	h := &documentCommand{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandGenerateCommitmentDocument, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.CommitmentID},
		cmd, cmd.Validate(), h)
	if err != nil {
		return api.CommitmentDocumentReceipt{}, err
	}
	out := api.CommitmentDocumentReceipt{Receipt: res}
	err = s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		records, err := postgres.CommitmentDocuments(ctx, exec, scope(ctx), res.ObjectID)
		if err != nil {
			return err
		}
		// One command makes one document, which keeps the command's key.
		if i := slices.IndexFunc(records, func(r purchaseorderdoc.Record) bool { return r.IdempotencyKey == cmd.IdempotencyKey }); i >= 0 {
			b := records[i].Binding
			out.Revision, out.Language, out.Number, out.Day = b.Revision, b.Language, b.Number, b.Day
			out.FileName, out.MimeType, out.DocumentSHA256, out.SizeBytes = b.FileName, b.MimeType, b.ContentSHA256, b.SizeBytes
		}
		return nil
	})
	return out, err
}

// documentView is document r of commitment c as the reads show it at instant now.
func documentView(c *commitment.Commitment, r purchaseorderdoc.Record, now time.Time) (api.CommitmentDocumentView, error) {
	entries, err := r.EntriesJSON()
	if err != nil {
		return api.CommitmentDocumentView{}, err
	}
	b := r.Binding
	return api.CommitmentDocumentView{Revision: b.Revision, RevisionHash: b.RevisionHash, Language: b.Language, Number: b.Number, Day: b.Day,
		SequenceRef: api.SequenceRef{ID: b.Sequence.ID, Revision: b.Sequence.Revision}, TemplateRef: api.TemplateRef{ID: b.Template.ID, Revision: b.Template.Revision},
		TemplateHash: b.TemplateHash, RendererVersion: b.RendererVersion, FileName: b.FileName, MimeType: b.MimeType, DocumentSHA256: b.ContentSHA256,
		SizeBytes: b.SizeBytes, GeneratedBy: r.By, GeneratedAt: b.GeneratedAt, EntriesSHA256: draft.Hash(entries),
		Current: b.Revision == c.Revision && b.RevisionHash == c.RevisionHash() && c.Sendable(now)}, nil
}

// withDocuments adds to v, the view of commitment c, its documents by revision and language, without their bytes. An
// order that is not issued has the number its documents carry, with the sequence that issued it: the issue will take it.
func withDocuments(ctx context.Context, exec bentopg.Executor, c *commitment.Commitment, v *api.CommitmentView) error {
	records, err := postgres.CommitmentDocuments(ctx, exec, scope(ctx), c.ID)
	if err != nil {
		return err
	}
	v.Documents = make([]api.CommitmentDocumentView, len(records))
	for i, r := range records {
		if v.Documents[i], err = documentView(c, r, v.CheckedAt); err != nil {
			return err
		}
	}
	if len(v.Documents) > 0 && c.Issue == nil {
		v.PONumber, v.SequenceRef = v.Documents[0].Number, v.Documents[0].SequenceRef
	}
	return nil
}

// GetCommitmentDocument returns a document with its bytes, audited as purchase.commitment.document.get (pur.read), to
// who sees the commitment as GetCommitment does. The bytes are verified against the binding on every read.
func (s Service) GetCommitmentDocument(ctx context.Context, id string, revision int64, language string) (api.CommitmentDocument, error) {
	var v api.CommitmentDocument
	switch {
	case !kernel.ValidIdentifier(id):
		return v, s.refuseRead(ctx, api.CommandGetCommitmentDocument, "/id")
	case revision < 1:
		return v, s.refuseRead(ctx, api.CommandGetCommitmentDocument, "/revision")
	}
	err := s.readCommitment(ctx, api.CommandGetCommitmentDocument, id, func(ctx context.Context, exec bentopg.Executor, c *commitment.Commitment) error {
		records, err := postgres.CommitmentDocuments(ctx, exec, scope(ctx), id)
		if err != nil {
			return err
		}
		r := purchaseorderdoc.Of(records, revision, language)
		if r == nil {
			return kernel.Reject(kernel.CodeNotFound, "/language", "The revision has no document in this language")
		}
		content, err := postgres.CommitmentDocumentContent(ctx, exec, scope(ctx), id, revision, language)
		if err != nil {
			return err
		}
		if err = purchaseorderdoc.Verify(r.Binding, content); err != nil {
			return err
		}
		v = api.CommitmentDocument{CommitmentID: id, Entries: map[string]string{}, Content: content}
		for _, e := range r.Entries {
			v.Entries[e.Name] = e.Value
		}
		v.Document, err = documentView(c, *r, s.Clock.Now())
		return err
	})
	if err != nil {
		return api.CommitmentDocument{}, err
	}
	return v, nil
}
