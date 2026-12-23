//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The purchase order's paper for its supplier (S8 round 2; purchase.commitment.document.generate) on PostgreSQL 16, on
// the PUR worlds of the commitment suite. What a paper says line by line is purchaseorderdoc's tests'; these are the
// number the order and its papers share, the revision in force, who may, and what is kept.

// purPapers makes papers of the module m's commitments in world w with the templates it publishes.
type purPapers struct {
	*purChange
	p      *purCommit
	en, zh purapi.TemplateRef
}

func newPurPapers(w *scenWorld, m func() *pur.Module) *purPapers {
	w.t.Helper()
	return papersOf(newPurChange(w, m))
}

// papersOf makes papers of the commitments x changes: it publishes the company's profile, where there is none, and a
// template for each language.
func papersOf(x *purChange) *purPapers {
	w := x.w
	w.t.Helper()
	d := &purPapers{purChange: x, p: x.x.p}
	if _, err := w.c.POL.GetConfig(w.author, polapi.KindCompanyProfile, "company.A"); err != nil {
		w.configure(w.author, w.reviewer, polapi.KindCompanyProfile, "company.A", 0, w.win.from, time.Time{}, companyData("USD"), true)
	}
	d.en, d.zh = d.template("po.en", polapi.LanguageEn, "PURCHASE ORDER"), d.template("po.zh", polapi.LanguageZhCN, "采购订单")
	return d
}

// purchasePaperSections are the sections of a purchase order's paper, with the clauses.
func purchasePaperSections() []string {
	required, _ := polapi.PurchaseOrderDocumentSectionsFor(polapi.PurchaseRendererVersion)
	return append(slices.Clone(required), "clauses")
}

func (d *purPapers) template(id, language, title string) purapi.TemplateRef {
	d.w.t.Helper()
	ref := d.w.configure(d.w.author, d.w.reviewer, polapi.KindPurchaseOrderDocumentTemplate, id, 0, d.w.win.from, time.Time{}, polapi.ConfigData{
		PurchaseOrderDocumentTemplate: &polapi.PurchaseOrderDocumentTemplate{Name: id, Language: language, RendererVersion: polapi.PurchaseRendererVersion,
			Title: title, Sections: purchasePaperSections(),
			Clauses: []string{"Goods as per the approved sample."}, FooterNote: "合成测试，非真实订单"}}, true)
	return purapi.TemplateRef{ID: ref.ConfigID, Revision: ref.Revision}
}

func (d *purPapers) cmd(id string, revision int64, t purapi.TemplateRef) purapi.GenerateCommitmentDocument {
	return purapi.GenerateCommitmentDocument{IdempotencyKey: d.w.key(), CommitmentID: id, Revision: revision, TemplateRef: t}
}

func (d *purPapers) generate(ctx context.Context, id string, revision int64, t purapi.TemplateRef) (purapi.CommitmentDocumentReceipt, error) {
	return d.m().GenerateCommitmentDocument(ctx, d.cmd(id, revision, t))
}

func (d *purPapers) generated(id string, revision int64, t purapi.TemplateRef) purapi.CommitmentDocumentReceipt {
	d.w.t.Helper()
	r, err := d.generate(d.w.author, id, revision, t)
	d.w.must(err)
	return r
}

func (d *purPapers) paper(id string, revision int64, language string) purapi.CommitmentDocument {
	d.w.t.Helper()
	v, err := d.m().GetCommitmentDocument(d.w.author, id, revision, language)
	d.w.must(err)
	return v
}

// approvedCommitment has the author request commitment id for draft r and the reviewer approve it.
func (d *purPapers) approvedCommitment(id string, r purapi.DraftReceipt) {
	d.w.t.Helper()
	_, err := d.p.request(d.w.author, id, r.ObjectID, r.DraftHash)
	d.w.must(err)
	_, err = d.p.approve(d.w.reviewer, id, 1, r.DraftHash)
	d.w.must(err)
}

// refused requires err to be a rejection of code want at member at.
func (d *purPapers) refused(what string, err error, want, at string) {
	d.w.t.Helper()
	if code(err) != want || path(err) != at {
		d.w.t.Fatalf("%s: %s at %s (%v), want %s at %s", what, code(err), path(err), err, want, at)
	}
}

func documentKeys(v purapi.CommitmentView) string {
	var out []string
	for _, x := range v.Documents {
		out = append(out, fmt.Sprintf("r%d %s %s %v", x.Revision, x.Language, x.Number, x.Current))
	}
	return strings.Join(out, ", ")
}

// oursOnThePurchaseOrder finds what the paper never prints: an ID of ours with its revision, a hash, an instant.
var oursOnThePurchaseOrder = regexp.MustCompile(`\br[0-9]+\b|[0-9a-f]{64}|T[0-9:.]+Z|(order|quote|purchase|commitment|offer|po|evidence)\.[a-z0-9]|[a-z]_[a-z]`)

// The way of the trade: the order is approved, printed, sent, and only then recorded as sent. The paper takes the
// purchase order's number, and the issue gets the same one; neither the state nor the row version moves; there is one
// paper per language; a retry returns the first; the order's read lists them.
func TestThePaperOfAPurchaseOrderIsMadeBeforeItIsRecordedAsSent(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	r, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	d.approvedCommitment("commitment.1", r)
	cmd := d.cmd("commitment.1", 1, d.en)
	first, err := w.pur.GenerateCommitmentDocument(w.author, cmd)
	w.must(err)
	number := numberOf("PO-", 1)
	if first.Status != purapi.StatusGenerated || first.ObjectID != "commitment.1" || first.RowVersion != 2 || first.Replayed || first.Number != number ||
		first.Revision != 1 || first.Language != "en" || first.Day != shanghaiDay(time.Now()) || first.FileName != number+"-r1-en.txt" ||
		first.MimeType != "text/plain" || len(first.DocumentSHA256) != 64 || first.SizeBytes == 0 {
		t.Fatalf("generate %+v", first)
	}
	again, err := w.module().GenerateCommitmentDocument(w.author, cmd) // a restarted process
	if err != nil || !again.Replayed || again.ActionID != first.ActionID || again.DocumentSHA256 != first.DocumentSHA256 || again.Number != number {
		t.Fatalf("replay %+v, %v", again, err)
	}
	other := cmd
	other.TemplateRef = d.zh
	_, err = w.pur.GenerateCommitmentDocument(w.author, other)
	w.want(err, kernel.CodeIdempotencyPayloadConflict)
	_, err = d.generate(w.author, "commitment.1", 1, d.en)
	d.refused("a second paper in the language", err, purapi.CodeBusinessKeyConflict, "/args/template_ref")
	agent := w.other("po.agent", kernel.ActorAI, allPermissions...)
	zh, err := d.generate(agent, "commitment.1", 1, d.zh)
	w.must(err)
	if zh.Number != number || zh.Language != "zh-CN" || zh.DocumentSHA256 == first.DocumentSHA256 || w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 {
		t.Fatalf("the Chinese paper %+v, %d numbers", zh, w.issuedOf(polapi.DocumentTypePurchaseOrder))
	}
	if status, version := d.p.state("commitment.1"); status != purapi.CommitmentApproved || version != 2 {
		t.Fatalf("the commitment moved: %s %d", status, version)
	}
	v := d.p.view(w.author, "commitment.1")
	if v.PONumber != number || v.SequenceRef != d.p.seq || !v.IssuedAt.IsZero() || documentKeys(v) != "r1 en "+number+" true, r1 zh-CN "+number+" true" {
		t.Fatalf("the approved order: number %q, documents %s", v.PONumber, documentKeys(v))
	}
	// The supplier names the number on the paper before anybody recorded that it was sent: the order is found by it.
	for what, q := range map[string]purapi.CommitmentListQuery{"by the number": {Number: number}, "by a part of it": {Search: number[3:]}} {
		page, err := w.pur.ListCommitments(w.author, q)
		if err != nil || len(page.Commitments) != 1 || page.Commitments[0].CommitmentID != "commitment.1" || page.Commitments[0].PONumber != number {
			t.Fatalf("%s: %+v, %v", what, page, err)
		}
	}
	if page, err := w.pur.ListCommitments(w.author, purapi.CommitmentListQuery{Number: "PO-0000-00001"}); err != nil || len(page.Commitments) != 0 {
		t.Fatalf("by another number: %+v, %v", page, err)
	}

	i, err := d.p.issue(w.author, "commitment.1", 2)
	w.must(err)
	v = d.p.view(w.author, "commitment.1")
	if i.PONumber != number || v.PONumber != number || v.SequenceRef != d.p.seq || documentKeys(v) != "r1 en "+number+" true, r1 zh-CN "+number+" true" ||
		w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 {
		t.Fatalf("the issue %+v, sequence %+v, documents %s", i, v.SequenceRef, documentKeys(v))
	}
	list, err := w.pur.GetOrderCommitments(w.author, "order.1")
	if err != nil || len(list) != 1 || documentKeys(list[0]) != documentKeys(v) {
		t.Fatalf("the order's list %+v, %v", list, err)
	}

	en := d.paper("commitment.1", 1, "en")
	text := string(en.Content)
	if en.CommitmentID != "commitment.1" || !en.Document.Current || en.Document.RevisionHash != r.DraftHash || en.Document.TemplateRef != d.en ||
		en.Document.SequenceRef != d.p.seq || en.Document.RendererVersion != polapi.PurchaseRendererVersion || en.Document.GeneratedBy != actorRef("human", "editor") ||
		en.Document.SizeBytes != len(en.Content) || en.Document.DocumentSHA256 != first.DocumentSHA256 || len(en.Document.EntriesSHA256) != 64 {
		t.Fatalf("the English paper %+v", en.Document)
	}
	for _, want := range []string{"PURCHASE ORDER", number, shanghaiDay(time.Now()), "合成企业", "supplier.1", "| 120 PCS | 5.00 |", "USD 600.00", "2027-01-15",
		"Goods as per the approved sample."} {
		if !strings.Contains(text, want) {
			t.Errorf("the paper does not say %q:\n%s", want, text)
		}
	}
	for _, never := range []string{"customer.1", "order.1", purReason, "合成采购单发出邮件"} {
		if strings.Contains(text, never) {
			t.Errorf("the paper says %q:\n%s", never, text)
		}
	}
	if found := oursOnThePurchaseOrder.FindString(text); found != "" {
		t.Errorf("the paper prints a reference of ours, %q:\n%s", found, text)
	}
	for name, want := range map[string]string{"content_sha256": first.DocumentSHA256, "revision_hash": r.DraftHash, "number": number} {
		if en.Entries[name] != want {
			t.Errorf("the record's %s is %q, want %q (%v)", name, en.Entries[name], want, en.Entries)
		}
	}
	for _, c := range []struct{ sql, want string }{
		{"UPDATE brant_pur.purchase_commitment_document SET number = 'PO-X'", "42501"},
		{"DELETE FROM brant_pur.purchase_commitment_document", "42501"},
	} {
		if got := sqlCode(w.exec("company.A", c.sql)); got != c.want {
			t.Errorf("%s: %s, want %s", c.sql, got, c.want)
		}
	}
	for _, sql := range []string{"UPDATE brant_pur.purchase_commitment_document SET language = 'en'", "DELETE FROM brant_pur.purchase_commitment_document"} {
		if got := sqlCode(w.purOwner(sql)); got != "23000" {
			t.Errorf("as the owner, %s: %s", sql, got)
		}
	}
	if n := w.count("company.B", "brant_pur.purchase_commitment_document"); n != 0 {
		t.Fatalf("another company reads %d documents", n)
	}
}

// The other order: recorded as sent first, then printed. A change makes revision 2: its paper carries the same number
// and says which it replaces; revision 1's stays readable and is no longer the one to send; revision 1 gets no other
// paper. The supplier's own code is CAT's published one. The confirmation and the cancellation follow.
func TestThePaperFollowsTheRevisionInForce(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	_, err := w.saveMapping(w.author, "mapping.s1", 0, catapi.ItemCode{PartyID: "supplier.1", PartyRole: catapi.RoleSupplier, ExternalCode: "HC-0417"}, "sku.1", w.spec)
	w.must(err)
	_, err = w.publishMapping(w.reviewer, "mapping.s1", 1, 1)
	w.must(err)
	r, err := w.prepare(w.author, "purchase.a46", "100", "offer.1")
	w.must(err)
	d.x.issued("commitment.1", r)
	number := numberOf("PO-", 1)
	if g := d.generated("commitment.1", 1, d.en); g.Number != number || g.RowVersion != 3 {
		t.Fatalf("after the issue %+v", g)
	}
	if text := string(d.paper("commitment.1", 1, "en").Content); !strings.Contains(text, "HC-0417") || strings.Contains(text, "replaces") {
		t.Fatalf("revision 1:\n%s", text)
	}
	d.changed("change.1", "commitment.1", 1, changeLine("110", "offer.1", "2027-01-20"), purapi.Acknowledgement{OrderLineID: "L1", Kind: purapi.DeviationDeliveryChanged,
		Reason: "合成：客户接受晚五天"})
	before := d.p.view(w.author, "commitment.1")
	if documentKeys(before) != "r1 en "+number+" false" {
		t.Fatalf("after the change: %s", documentKeys(before))
	}
	_, err = d.generate(w.author, "commitment.1", 1, d.zh)
	d.refused("a paper of the revision before", err, purapi.CodeReferenceStale, "/args/revision")
	g := d.generated("commitment.1", 2, d.en)
	d.generated("commitment.1", 2, d.zh)
	after := d.p.view(w.author, "commitment.1")
	if g.Number != number || g.FileName != number+"-r2-en.txt" || after.RowVersion != before.RowVersion || after.Status != before.Status ||
		documentKeys(after) != "r1 en "+number+" false, r2 en "+number+" true, r2 zh-CN "+number+" true" || w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 {
		t.Fatalf("revision 2 %+v, documents %s", g, documentKeys(after))
	}
	today := shanghaiDay(time.Now())
	en, zh := string(d.paper("commitment.1", 2, "en").Content), string(d.paper("commitment.1", 2, "zh-CN").Content)
	if !strings.Contains(en, "Revision: 2, replaces revision 1 of "+today) || !strings.Contains(en, "110 PCS") || !strings.Contains(en, "2027-01-20") ||
		!strings.Contains(en, "USD 550.00") || !strings.Contains(zh, today) || !strings.Contains(zh, "110") {
		t.Fatalf("revision 2:\n%s\n%s", en, zh)
	}
	if old := d.paper("commitment.1", 1, "en"); old.Document.Current || !strings.Contains(string(old.Content), "100 PCS") {
		t.Fatalf("revision 1 is kept as it was sent: %+v", old.Document)
	}
	_, err = d.p.confirm(w.author, "commitment.1", after.RowVersion, "")
	w.must(err)
	if v := d.p.view(w.author, "commitment.1"); v.Status != purapi.CommitmentConfirmed || !v.Documents[1].Current {
		t.Fatalf("confirmed: %s", documentKeys(v))
	}
	_, err = d.cancel(w.author, "commitment.1", after.RowVersion+1)
	w.must(err)
	v := d.p.view(w.author, "commitment.1")
	if documentKeys(v) != "r1 en "+number+" false, r2 en "+number+" false, r2 zh-CN "+number+" false" {
		t.Fatalf("cancelled: %s", documentKeys(v))
	}
	_, err = d.generate(w.author, "commitment.1", v.Revision, d.en)
	d.refused("a paper of a cancelled order", err, kernel.CodeInvalidState, "/args/commitment_id")
	d.paper("commitment.1", 2, "en") // still read
}

// The company replaces its numbering rule between the two commands: the order keeps the number it has, whichever took
// it, and its record names the rule that issued it.
func TestAPurchaseOrderKeepsItsNumberWhenTheRuleIsReplacedBetweenPaperAndIssue(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	r, err := w.prepare(w.author, "purchase.a46", "100", "offer.1")
	w.must(err)
	d.approvedCommitment("commitment.1", r)
	g := d.generated("commitment.1", 1, d.en)
	old := d.p.seq
	w.retireRule(w.reviewer, old.ID, 2)
	_, err = d.p.issue(w.author, "commitment.1", 2)
	if err == nil {
		t.Fatal("the issue names a rule that is not in force")
	}
	next := w.configure(w.author, w.reviewer, polapi.KindNumberSequence, "po.seq.next", 0, w.win.from, time.Time{}, polapi.ConfigData{
		NumberSequence: &polapi.NumberSequence{DocumentType: polapi.DocumentTypePurchaseOrder, Prefix: "NPO-", Width: 5, Reset: polapi.ResetAnnual,
			TimeZone: "Asia/Shanghai"}}, true)
	d.p.seq = purapi.SequenceRef{ID: next.ConfigID, Revision: next.Revision}
	i, err := d.p.issue(w.author, "commitment.1", 2)
	w.must(err)
	v := d.p.view(w.author, "commitment.1")
	zh := d.generated("commitment.1", 1, d.zh)
	if i.PONumber != g.Number || v.SequenceRef != old || zh.Number != g.Number || w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 ||
		!strings.HasPrefix(g.Number, "PO-") {
		t.Fatalf("the paper %s, the issue %s by %+v, the second paper %s", g.Number, i.PONumber, v.SequenceRef, zh.Number)
	}
}

// Whose paper it is, and when there is none: every refusal, and that a refused one takes no number and stores nothing.
func TestAPaperIsRefusedAsTheIssueIs(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	r, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	_, err = d.generate(w.author, "commitment.none", 1, d.en)
	d.refused("no such order", err, kernel.CodeNotFound, "/args/commitment_id")
	_, err = d.p.request(w.author, "commitment.1", r.ObjectID, r.DraftHash)
	w.must(err)
	_, err = d.generate(w.author, "commitment.1", 1, d.en)
	w.want(err, purapi.CodePurchaseCommitmentNotApproved)
	_, err = d.p.reject(w.reviewer, "commitment.1", 1, r.DraftHash)
	w.must(err)
	_, err = d.generate(w.author, "commitment.1", 1, d.en)
	w.want(err, purapi.CodePurchaseCommitmentNotApproved)

	d.approvedCommitment("commitment.2", r)
	_, err = d.generate(w.author, "commitment.2", 2, d.en)
	d.refused("another revision", err, purapi.CodeReferenceStale, "/args/revision")
	_, err = d.generate(w.author, "commitment.2", 1, purapi.TemplateRef{ID: "po.none", Revision: 1})
	d.refused("no such template", err, kernel.CodeReferenceInvalid, "/args/template_ref")
	_, err = d.generate(w.author, "commitment.2", 1, purapi.TemplateRef{ID: d.en.ID, Revision: 9})
	d.refused("no such revision of the template", err, kernel.CodeReferenceInvalid, "/args/template_ref")
	_, err = w.saveConfig(w.author, polapi.KindPurchaseOrderDocumentTemplate, "po.draft", 0, w.win.from, time.Time{}, polapi.ConfigData{
		PurchaseOrderDocumentTemplate: &polapi.PurchaseOrderDocumentTemplate{Name: "po.draft", Language: polapi.LanguageEn, RendererVersion: polapi.PurchaseRendererVersion,
			Title: "PURCHASE ORDER", Sections: purchasePaperSections(), Clauses: []string{"x"}}})
	w.must(err)
	_, err = d.generate(w.author, "commitment.2", 1, purapi.TemplateRef{ID: "po.draft", Revision: 1})
	d.refused("a template nobody has published", err, polapi.CodeConfigNotActive, "/args/template_ref")
	_, err = w.pur.GenerateCommitmentDocument(w.author, purapi.GenerateCommitmentDocument{IdempotencyKey: w.key(), CommitmentID: "commitment.2", TemplateRef: d.en})
	d.refused("no revision stated", err, kernel.CodeSchemaInvalid, "/args/revision")

	stranger := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "stranger"), Permissions: allPermissions,
		DataScope: authorizationScope("own")})
	_, err = d.generate(stranger, "commitment.2", 1, d.en)
	d.refused("another person's order", err, kernel.CodeNotFound, "/args/commitment_id")
	seller := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "seller"), DataScope: "company",
		Permissions: without(allPermissions, purapi.CommandGenerateCommitmentDocument)})
	_, err = d.generate(seller, "commitment.2", 1, d.en)
	w.want(err, kernel.CodePermissionDenied)
	_, err = d.generate(withoutNumberIssue(w.world, "buyer"), "commitment.2", 1, d.en)
	deniedTheNumber(t, "purchase.commitment.document.generate", err, "/args/commitment_id")

	w.pur.Clock = purClock{shift: 3 * time.Hour}
	_, err = d.generate(w.author, "commitment.2", 1, d.en)
	w.want(err, purapi.CodeApprovalExpired)
	w.pur.Clock = purClock{}
	if n, k := w.issuedOf(polapi.DocumentTypePurchaseOrder), w.count("company.A", "brant_pur.purchase_commitment_document"); n != 0 || k != 0 {
		t.Fatalf("the refused ones took %d numbers and stored %d documents", n, k)
	}

	g := d.generated("commitment.2", 1, d.en)
	if _, err = w.pur.GetCommitmentDocument(stranger, "commitment.2", 1, "en"); code(err) != kernel.CodeNotFound {
		t.Fatalf("another person reads the paper: %v", err)
	}
	if _, err = w.pur.GetCommitmentDocument(w.author, "commitment.2", 1, "zh-CN"); code(err) != kernel.CodeNotFound || path(err) != "/language" {
		t.Fatalf("a paper that is not there: %v", err)
	}
	if v, err := w.pur.GetCommitmentDocument(seller, "commitment.2", 1, "en"); err != nil || v.Document.DocumentSHA256 != g.DocumentSHA256 {
		t.Fatalf("who sees the order reads its paper: %v", err)
	}
	w.pur.Clock = purClock{shift: 3 * time.Hour}
	if v := d.p.view(w.author, "commitment.2"); v.State != purapi.CommitmentStateExpired || v.Documents[0].Current {
		t.Fatalf("the paper of an approval that ran out is not to be sent: %s", documentKeys(v))
	}
	w.pur.Clock = purClock{}
	_, err = d.p.revoke(w.reviewer, "commitment.2", 2)
	w.must(err)
	_, err = d.generate(w.author, "commitment.2", 1, d.zh)
	w.want(err, purapi.CodePurchaseCommitmentNotApproved)
	if v := d.p.view(w.author, "commitment.2"); v.Documents[0].Current {
		t.Fatalf("the paper of a revoked approval is not to be sent: %s", documentKeys(v))
	}
	// The draft's next request is another order, and takes another number.
	d.approvedCommitment("commitment.3", r)
	if next := d.generated("commitment.3", 1, d.en); next.Number == g.Number {
		t.Fatalf("two orders share %s", next.Number)
	}
	trail, err := w.pur.Audit(w.author)
	w.must(err)
	if !slices.ContainsFunc(trail, func(e kernel.AuditEntry) bool {
		return e.Command == purapi.CommandGetCommitmentDocument && e.ObjectID == "commitment.2"
	}) {
		t.Fatal("the read of a paper is not in the audit trail")
	}
}

// Two people print at once, and one prints while the other records that it was sent: one paper, one number.
func TestPapersMadeAtOnceShareOneNumber(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	r, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	d.approvedCommitment("commitment.1", r)
	generate := func(ctx context.Context, t purapi.TemplateRef) func() error {
		cmd := d.cmd("commitment.1", 1, t)
		return func() error { _, err := w.pur.GenerateCommitmentDocument(ctx, cmd); return err }
	}
	got := raceTwo(generate(w.author, d.en), generate(w.reviewer, d.en))
	slices.Sort(got)
	if !slices.Equal(got, []string{purapi.CodeBusinessKeyConflict, "OK"}) {
		t.Fatalf("two papers at once: %v", got)
	}
	issue := d.p.issueCmd("commitment.1", 2)
	got = raceTwo(generate(w.author, d.zh), func() error { _, err := w.pur.IssueCommitment(w.reviewer, issue); return err })
	if !slices.Equal(got, []string{"OK", "OK"}) {
		t.Fatalf("the paper and the issue at once: %v", got)
	}
	number := numberOf("PO-", 1)
	if v := d.p.view(w.author, "commitment.1"); v.PONumber != number || documentKeys(v) != "r1 en "+number+" true, r1 zh-CN "+number+" true" ||
		w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 {
		t.Fatalf("%q, documents %s, %d numbers", v.PONumber, documentKeys(v), w.issuedOf(polapi.DocumentTypePurchaseOrder))
	}
}

// The same command after a transaction that did not commit: nothing is stored, and the retry makes the paper with the
// number POL issued the first time.
func TestThePaperAfterARollbackKeepsItsNumber(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	r, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	d.approvedCommitment("commitment.1", r)
	cmd := d.cmd("commitment.1", 1, d.en)
	restore := w.failInsert("brant_pur.purchase_commitment_document")
	_, err = w.pur.GenerateCommitmentDocument(w.author, cmd)
	restore()
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the paper whose transaction fails: %v", err)
	}
	if n := w.count("company.A", "brant_pur.purchase_commitment_document"); n != 0 || w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 {
		t.Fatalf("after the rollback: %d documents, %d numbers", n, w.issuedOf(polapi.DocumentTypePurchaseOrder))
	}
	again, err := w.pur.GenerateCommitmentDocument(w.author, cmd)
	if err != nil || again.Replayed || again.Number != numberOf("PO-", 1) || w.issuedOf(polapi.DocumentTypePurchaseOrder) != 1 {
		t.Fatalf("the retry %+v, %v", again, err)
	}
}

// The bytes are verified on every read: a paper that is not what was stored is refused, not shown. The database refuses
// such bytes, also from the owner; the test lifts its check for that one statement and puts it back.
func TestAPaperThatIsNotTheStoredOneIsRefused(t *testing.T) {
	w := newPurWorld(t)
	d := newPurPapers(w.scenWorld, func() *pur.Module { return w.pur })
	r, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	d.approvedCommitment("commitment.1", r)
	d.generated("commitment.1", 1, d.en)
	const table = "brant_pur.purchase_commitment_document"
	off, on := "ALTER TABLE "+table+" DISABLE TRIGGER USER", "ALTER TABLE "+table+" ENABLE TRIGGER USER"
	edit := "UPDATE " + table + " SET content = convert_to(replace(convert_from(content, 'UTF8'), 'USD 600.00', 'USD 900.00'), 'UTF8')"
	if got := sqlCode(w.purOwner(off, edit, on)); got != "23514" {
		t.Fatalf("the database keeps bytes that are not the bound ones: %s", got)
	}
	var name, check string
	w.must(w.execScan("company.A", `SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = '`+table+`'::regclass
		AND pg_get_constraintdef(oid) LIKE '%sha256(content)%'`, &name, &check))
	w.must(w.purOwner(off, "ALTER TABLE "+table+" DROP CONSTRAINT "+name, edit, on))
	restored := false
	restore := func() {
		if !restored {
			restored = true
			w.must(w.purOwner(off, strings.NewReplacer("'USD 600.00', 'USD 900.00'", "'USD 900.00', 'USD 600.00'").Replace(edit), on,
				"ALTER TABLE "+table+" ADD CONSTRAINT "+name+" "+check))
		}
	}
	defer restore()
	_, err = w.pur.GetCommitmentDocument(w.author, "commitment.1", 1, "en")
	d.refused("altered bytes", err, purapi.CodeDocumentIntegrityFailure, "/document")
	restore()
	d.paper("commitment.1", 1, "en")
}

// On TRD's real sales order and over HTTP: nothing of the customer, of what they pay and of why this supplier was
// chosen is on the paper; an AI agent's write is refused at the transport; the bytes arrive as they are kept.
func TestThePaperOfARealOrderSaysNothingOfTheCustomer(t *testing.T) {
	q := newOrderWorld(t)
	order := q.activeOrder("quote.1")
	d := newPurPapers(q.scenWorld, func() *pur.Module { return q.c.PUR })
	r, err := q.c.PUR.PrepareDraft(q.author, purapi.PrepareDraft{IdempotencyKey: q.key(), DraftID: "purchase.http", OrderID: order.ObjectID,
		Lines: []purapi.DraftLine{purLine("120", purSource("offer.1"))}, SelectionReason: purReason})
	q.must(err)
	d.approvedCommitment("commitment.http", r)
	is := newIssuer(t)
	handler, err := q.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	q.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	ed := &client{t: t, base: srv.URL, token: is.token(q.tenant, "company.A", "editor", "human")}
	args := map[string]any{"commitment_id": "commitment.http", "revision": 1, "template_ref": map[string]any{"id": d.en.ID, "revision": d.en.Revision}}
	g := ed.command("pur", purapi.Contract, purapi.CommandGenerateCommitmentDocument, args)
	if g["status"] != "generated" || g["row_version"] != float64(2) || g["object_id"] != "commitment.http" {
		t.Fatalf("generate %v", g)
	}
	q.other("po.agent", kernel.ActorAI, allPermissions...)
	ai := &client{t: t, base: srv.URL, token: is.token(q.tenant, "company.A", "po.agent", "ai"), n: 600}
	if status, out := ai.try("pur", purapi.Contract, purapi.CommandGenerateCommitmentDocument, args); status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
		t.Fatalf("an agent over HTTP: %d %v", status, out)
	}
	base := "/api/brant/v1/pur/purchase_commitments/commitment.http"
	status, v := ed.do("GET", base, nil)
	docs, _ := v["documents"].([]any)
	if status != http.StatusOK || len(docs) != 1 || docs[0].(map[string]any)["language"] != "en" || docs[0].(map[string]any)["current"] != true {
		t.Fatalf("the order %d %v", status, v["documents"])
	}
	number, _ := docs[0].(map[string]any)["number"].(string)
	if number != numberOf("PO-", 1) {
		t.Fatalf("the paper's number %q", number)
	}
	status, v = ed.do("GET", base+"/revisions/1/documents/en", nil)
	content, err := base64.StdEncoding.DecodeString(fmt.Sprint(v["content"]))
	if status != http.StatusOK || err != nil || len(content) != int(v["document"].(map[string]any)["size_bytes"].(float64)) {
		t.Fatalf("the paper %d %v", status, v)
	}
	if status, v = ed.do("GET", base+"/revisions/1/documents/fr", nil); status != http.StatusNotFound {
		t.Fatalf("a language there is none of: %d %v", status, v)
	}
	text := string(content)
	for _, want := range []string{number, "120 PCS", "USD 600.00", "2027-01-15"} {
		if !strings.Contains(text, want) {
			t.Errorf("the paper does not say %q:\n%s", want, text)
		}
	}
	sold := q.getOrder(order.ObjectID)
	for _, never := range []string{"customer.1", "contact.1", order.ObjectID, "quote.1", sold.Number, sold.OrderNumber, "8.00", "960.00", purReason, "2027-01-31",
		q.snap.SnapshotID, "review."} {
		if never != "" && strings.Contains(text, never) {
			t.Errorf("the paper says %q:\n%s", never, text)
		}
	}
	if found := oursOnThePurchaseOrder.FindString(text); found != "" {
		t.Errorf("the paper prints a reference of ours, %q:\n%s", found, text)
	}
}
