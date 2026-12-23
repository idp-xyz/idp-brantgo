package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads the workbench's 单据编号 page is built from (S7-11; numbering design chapter 05). A
// company defines and maintains the numbering rule of every business document itself, with the
// commands it has for every configuration (config.save_draft, config.publish by a second person,
// config.retire). What a page cannot know without computing, and the workbench computes nothing of
// the business, these reads say: which documents exist to be numbered and what the standard rule of
// each is; what a stored rule, a draft included, would issue, and whether its publication would be
// refused; where the counters stand; and what a number was issued for. Each is an audited read under
// pol.read, of the caller's company. None issues a number or moves a counter.

// DocumentType is one business document the numbering design numbers: the catalogue's row. Name
// is what people call the document, in Chinese as the role templates name their jobs, so that a
// type registered later is named without a release of the workbench. Context is the bounded
// context that owns the document. Commands are the commands at which its number is taken by the
// design; NumberedBy are the commands that take a number of it today, none when nothing numbers the
// document yet (the contexts follow with S7-12). StandardTemplate and StandardReset are the default
// rule of the design, which a company adopts or replaces by its own.
type DocumentType struct {
	Code             string
	Name             string
	Context          string
	Commands         []string
	NumberedBy       []string
	StandardTemplate string
	StandardReset    string
}

// documentCatalogue is the table of numbering design chapter 02 (docs/00_START_HERE/tools/data/
// document_numbering_design.json, which a test holds equal to this). The annual standard is
// PREFIX-{yyyy}-{seq:6}, the monthly one PREFIX-{yyyy}{mm}-{seq:5}; no two standards can form the
// same number. NumberedBy is read from the code of TRD, PUR, FUL, INQ, SUP, MFG, QLT, CNX, STK, CLM
// and STL, not from the design: since S7-12 batch 4 every type is numbered.
var documentCatalogue = []DocumentType{
	{DocumentTypeQuote, "报价", "trd", []string{"quote.activate", "quote.replace"}, []string{"quote.activate", "quote.replace"}, "QT-{yyyy}-{seq:6}", ResetAnnual},
	// One purchase order has one number of this type (S8 round 2): the order takes it when it is issued, and its paper
	// carries the same one, whichever of the two commands comes first.
	{DocumentTypePurchaseOrder, "采购订单", "pur", []string{"purchase.commitment.issue"},
		[]string{"purchase.commitment.issue", "purchase.commitment.document.generate"}, "PO-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypeInvoice, "商业发票", "ful", []string{"shipment_document.prepare"}, []string{"shipment_document.prepare"}, "CI-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypePackingList, "装箱单", "ful", []string{"shipment_document.prepare"}, []string{"shipment_document.prepare"}, "PL-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypeProformaInvoice, "形式发票", "trd", []string{"order.document.generate"}, []string{"order.document.generate"}, "PI-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypeRfq, "客户询价", "inq", []string{"rfq.confirm_scope"}, []string{"rfq.confirm_scope"}, "INQ-{yyyy}-{seq:6}", ResetAnnual},
	// A supplier RFQ takes its number when it is saved and has none (S7-12 batch 2): the number is on
	// what is sent to the supplier. A draft saved before supplier RFQs were numbered and issued
	// without being saved again takes it as it is issued (the review round of batch 2), so
	// supplier_rfq.record_issued numbers it too.
	{DocumentTypeSupplierRfq, "供应商询价", "sup", []string{"supplier_rfq.save_draft"}, []string{"supplier_rfq.save_draft", "supplier_rfq.record_issued"},
		"RFQ-{yyyy}-{seq:6}", ResetAnnual},
	// One sales order has one number of this type (S7-12): the order takes it when it is activated,
	// and its sales contract document carries the same one, whichever of the two commands comes
	// first (the business reference of both is the order ID). An open order of an old system is
	// activated by the decision that takes it over (order.opening.decide).
	{DocumentTypeOrder, "销售订单（销售合同）", "trd", []string{"order.activate", "order.opening.decide"},
		[]string{"order.activate", "order.opening.decide", "order.document.generate"}, "SC-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypeOrderAmendment, "合同变更", "trd", []string{"order.amendment.apply"}, []string{"order.amendment.apply"}, "SCA-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypePurchaseOrderChange, "采购订单变更", "pur", []string{"purchase.commitment.change.apply"}, []string{"purchase.commitment.change.apply"},
		"POA-{yyyy}-{seq:6}", ResetAnnual},
	{DocumentTypeSupplierDelivery, "供应商交货单", "pur", []string{"supplier_delivery.verify"}, []string{"supplier_delivery.verify"}, "SDN-{yyyy}-{seq:6}",
		ResetAnnual},
	// An inspection report takes its number as the inspection is recorded (S7-12 batch 3); a
	// re-inspection or a correction is a new inspection with a number of its own.
	{DocumentTypeInspection, "验货报告", "qlt", []string{"inspection.record"}, []string{"inspection.record"}, "QC-{yyyy}-{seq:6}", ResetAnnual},
	// A settlement statement takes its number as it is confirmed (S7-12 batch 4): a sales statement one of
	// sales_statement, a purchase statement one of purchase_statement — the statement's kind decides which.
	{DocumentTypeSalesStatement, "客户对账单", "stl", []string{"settlement.confirm"}, []string{"settlement.confirm"}, "ARS-{yyyy}{mm}-{seq:5}",
		ResetMonthly},
	{DocumentTypePurchaseStatement, "供应商对账单", "stl", []string{"settlement.confirm"}, []string{"settlement.confirm"}, "APS-{yyyy}{mm}-{seq:5}",
		ResetMonthly},
	// A credit note takes its number as it is confirmed (S7-12 batch 4); a rejected one takes none.
	{DocumentTypeCreditNote, "贷项通知", "stl", []string{"credit.confirm"}, []string{"credit.confirm"}, "CN-{yyyy}{mm}-{seq:5}", ResetMonthly},
	// A fund record takes its number as it is recorded (S7-12 batch 4): a receipt voucher's when the money
	// came in, a payment voucher's when it went out — its direction decides which. An opening
	// prepayment's record takes none.
	{DocumentTypeFundReceipt, "收款单", "stl", []string{"fund.record"}, []string{"fund.record"}, "RV-{yyyy}{mm}-{seq:5}", ResetMonthly},
	{DocumentTypeFundPayment, "付款单", "stl", []string{"fund.record"}, []string{"fund.record"}, "PV-{yyyy}{mm}-{seq:5}", ResetMonthly},
	// A charge and a payable adjustment take their numbers as they are confirmed (S7-12 batch 4).
	{DocumentTypeCharge, "费用单", "stl", []string{"charge.confirm"}, []string{"charge.confirm"}, "CHG-{yyyy}{mm}-{seq:5}", ResetMonthly},
	{DocumentTypePayableAdjustment, "应付调整", "stl", []string{"payable_adjustment.confirm"}, []string{"payable_adjustment.confirm"},
		"APA-{yyyy}{mm}-{seq:5}", ResetMonthly},
	// An export declaration takes our number as its case is confirmed (S7-12 batch 3); customs' own
	// declaration number is recorded from a receipt, beside it.
	{DocumentTypeExportDeclaration, "报关资料", "cnx", []string{"declaration_case.confirm"}, []string{"declaration_case.confirm"}, "DEC-{yyyy}-{seq:6}",
		ResetAnnual},
	// A shipment takes its number when it is first prepared (S7-12 batch 3): booking needs it.
	{DocumentTypeShipment, "出运单", "ful", []string{"shipment.prepare"}, []string{"shipment.prepare"}, "SH-{yyyy}-{seq:6}", ResetAnnual},
	// A goods receipt, a goods issue and a stock adjustment take their numbers as their movement is
	// recorded (S7-12 batch 3); the movements shipment.confirm writes and those of a handover take none.
	{DocumentTypeStockReceipt, "入库单", "stk", []string{"stock.receive"}, []string{"stock.receive"}, "GRN-{yyyy}{mm}-{seq:5}", ResetMonthly},
	{DocumentTypeStockIssue, "出库单", "stk", []string{"stock.issue"}, []string{"stock.issue"}, "GIN-{yyyy}{mm}-{seq:5}", ResetMonthly},
	{DocumentTypeStockAdjustment, "库存调整单", "stk", []string{"stock.adjust"}, []string{"stock.adjust"}, "SAJ-{yyyy}{mm}-{seq:5}", ResetMonthly},
	{DocumentTypeSubcontractOrder, "委外加工单", "mfg", []string{"subcontract_order.issue"}, []string{"subcontract_order.issue"}, "SUB-{yyyy}-{seq:6}",
		ResetAnnual},
	// A claim takes its number as it is opened (S7-12 batch 3).
	{DocumentTypeClaim, "索赔", "clm", []string{"claim.open"}, []string{"claim.open"}, "CLM-{yyyy}-{seq:6}", ResetAnnual},
}

// DocumentTypes returns the catalogue of document types, in the order of the design's table.
func DocumentTypes() []DocumentType {
	out := slices.Clone(documentCatalogue)
	for i := range out {
		out[i].Commands, out[i].NumberedBy = slices.Clone(out[i].Commands), slices.Clone(out[i].NumberedBy)
	}
	return out
}

// DocumentTypeScheme is the answer of the catalogue read: every document type with what the
// caller's company has for it. At is the instant the company's state was read at. TimeZone is the
// time zone of the company's profile in force (the company_profile whose ID is the company's),
// empty when there is none: a standard draft counts its periods in it.
type DocumentTypeScheme struct {
	At            time.Time
	TimeZone      string
	DocumentTypes []DocumentTypeState
}

// DocumentTypeState is a document type and the company's number sequences of it. Numbered says
// whether a command takes a number of the type today (NumberedBy is not empty). Sequences are all
// the company's sequences of the type, the one in force first, then one published but not in force,
// then drafts, then those that ended. StandardDraft is what adopting the standard rule saves,
// present exactly when no sequence of the type is in force, published or a draft and the company's
// time zone is known.
type DocumentTypeState struct {
	Code             string
	Name             string
	Context          string
	Commands         []string
	NumberedBy       []string
	Numbered         bool
	StandardTemplate string
	StandardReset    string `enum:"annual,quarterly,monthly,daily,never"`
	Sequences        []SequenceState
	StandardDraft    *StandardDraft
}

// States of a number sequence in the catalogue.
const (
	SequenceInForce = "in_force" // its active revision is of the type and valid now: number.issue accepts it
	SequenceActive  = "active"   // its active revision is of the type, and its validity has not begun or has ended
	SequenceDraft   = "draft"    // it has a draft of the type and no active revision of the type
	SequenceEnded   = "ended"    // it has neither; its latest revision was of the type and was retired, discarded or superseded
)

// SequenceState is one number sequence of a document type and what it is now (State). A sequence
// belongs to the type of its active revision and to the type of its draft; one with neither to the
// type of its latest revision. ActiveRevision is its active revision when that revision is of the
// type, 0 otherwise; InForce whether State is in_force. WorkingRevision is its draft when the draft
// is of the type, 0 otherwise. LastRevision and LastStatus are its latest revision and that
// revision's status, whatever the type: what an ended sequence is read by. Current is what the
// revision in force produces now; a draft's or another revision's rule is the preview read's.
type SequenceState struct {
	ConfigID        string
	RootVersion     int64
	State           string `enum:"in_force,active,draft,ended"`
	ActiveRevision  int64
	InForce         bool
	WorkingRevision int64
	LastRevision    int64
	LastStatus      string `enum:"working,active,superseded,retired,discarded"`
	Current         *CurrentRule
	// Draft is what a publication of the working revision would answer now (S7-12), for a sequence
	// that has one: the judgement the preview of that revision states (NumberPreview's
	// PublicationRefusal and CollidesWith), so a page that lists drafts asks no preview per draft.
	Draft *DraftPublication
}

// DraftPublication is what config.publish would answer for a sequence's working revision Revision
// as far as it can be known without the publisher: PublicationRefusal and CollidesWith as
// NumberPreview states them for that revision, both absent when nothing known refuses it.
type DraftPublication struct {
	Revision           int64
	PublicationRefusal *Refusal
	RuleOfType         *ConfigRef
	CollidesWith       *ConfigRef
}

// CurrentRule is what a sequence's revision in force produces at the catalogue's instant (At):
// the members of its preview an overview shows, computed by the functions the preview computes
// them with, so that a row and the preview of the same revision say the same. Template, Reset and
// TimeZone are the rule as the numbering library reads it; Period and LastValue the counter it
// counts on; Next the number its next number.issue forms, NextRefusal in its place when none can
// be formed.
type CurrentRule struct {
	Revision       int64
	Template       string
	CheckAlgorithm string `enum:"mod10,luhn,mod11"`
	Reset          string `enum:"annual,quarterly,monthly,daily,never"`
	TimeZone       string
	Period         string
	LastValue      int64
	Next           *NextNumber
	NextRefusal    *Refusal
}

// StandardDraft is the arguments of the config.save_draft that adopts the standard rule of a
// document type: the page sends them as they are, with an idempotency key of its own, and a second
// person publishes the draft like any other. ID is number.<code>, or number.<code>.<n> when that
// configuration holds something else; ExpectedVersion is 0 for a new configuration and the root
// version of one whose revisions all ended. ValidFrom is At to the second. Data is the standard
// template with its reset, in the company's time zone.
type StandardDraft struct {
	Kind            string
	ID              string
	ExpectedVersion int64
	ValidFrom       time.Time
	Data            NumberSequence
}

// Refusal is a rejection a command would answer, as a read states it: the code, the path of the
// member and the reason, exactly as the command would.
type Refusal struct {
	Code   string
	Path   string
	Reason string
}

// NumberPreview is what a stored number_sequence revision produces, a draft included: decided by
// the functions number.issue and config.publish decide with, and issuing nothing. At is the
// instant of the read.
//
// Template is the template the numbering library is given (for a prefix and a width, the template
// they mean), Reset the reset the library derives from it, Capacity the largest counter value its
// sequence token holds.
//
// SequenceRefusal is what number.issue answers at At for the revision itself, before it looks at
// the counter: CONFIG_NOT_ACTIVE for a draft or an ended revision, CONFIG_EXPIRED outside its
// validity (both at /args/sequence); absent when number.issue accepts the revision.
//
// NumbersAt is the instant the numbers below are formed for: At when the revision's validity
// contains At, and the first instant of its validity when that has not begun, since a number
// formed today would be of a period the revision can never be in force in. It is absent, with all
// the members below, for a revision that will never issue again: one that was superseded, retired
// or discarded, or whose validity has ended.
//
// Period is the library's key of the period NumbersAt falls in, in TimeZone, and LastValue the
// counter of DocumentType and Period as it stands (0: no number yet); sequences of one document
// type share it. Next is the number a number.issue of this revision at NumbersAt forms from that
// counter: the next value whose number is free. When SequenceRefusal is absent it is what the next
// issue returns. NextRefusal stands in its place when no number can be formed (SEQUENCE_EXHAUSTED,
// or BUSINESS_KEY_CONFLICT when too many numbers of the format are another sequence's).
// LastNumber is the number of the period's last value (Capacity). NextPeriod is the period after
// Period, absent for a sequence that never resets.
//
// PublicationRefusal is, for a draft (Status working), what config.publish would answer at At
// whoever published it: the first rejection that depends on the stored draft and the company's
// state alone, from the judgement the command itself makes — the draft's content as today's rules
// judge it (TEMPLATE_INVALID, INVALID_KNOWN_VALUE), its validity not containing At (CONFIG_EXPIRED
// at /args/revision: a draft is published only while it is valid, so one that is valid from a later
// day is published from that day on, which the reason then names), its references, and a format
// that can form another format's numbers (BUSINESS_KEY_CONFLICT at the template or the prefix). It
// cannot state what only a publication knows: whether the publisher may publish this kind
// (PERMISSION_DENIED), whether the publisher is the draft's last editor
// (INDEPENDENT_REVIEW_REQUIRED), the expected version, and the evidence cited and whether the
// publisher reads it. CollidesWith is the sequence revision whose numbers the draft's format can
// form, stated whenever there is one, also when PublicationRefusal is an earlier rejection: it is
// what the publication will answer once that one is gone.
type NumberPreview struct {
	Sequence           ConfigRef
	Status             string `enum:"working,active,superseded,retired,discarded"`
	DocumentType       string
	Template           string
	CheckAlgorithm     string `enum:"mod10,luhn,mod11"`
	Reset              string `enum:"annual,quarterly,monthly,daily,never"`
	TimeZone           string
	Capacity           int64
	At                 time.Time
	SequenceRefusal    *Refusal
	NumbersAt          time.Time
	NumbersAtLocal     string // NumbersAt in TimeZone, with its offset (RFC 3339), as NextPeriod.BeginsAtLocal
	Period             string
	LastValue          *int64 // nil without NumbersAt: a revision that issues nothing more counts on no period
	Next               *NextNumber
	NextRefusal        *Refusal
	LastNumber         string
	NextPeriod         *NextPeriod
	PublicationRefusal *Refusal
	// RuleOfType is, for a draft, the published revision of another sequence that is the numbering
	// rule of the draft's document type: a document type has one rule in a company (the owner's
	// decision of 2026-12-02), so the draft is not published while it stands — BUSINESS_KEY_CONFLICT
	// at /args/data/document_type — until that rule is retired; the rule itself is changed by a new
	// revision of its own configuration. Stated, like CollidesWith, also when an earlier rejection
	// is the one PublicationRefusal answers.
	RuleOfType   *ConfigRef
	CollidesWith *ConfigRef
}

// NextNumber is a number an issue would form and the counter value it takes. SkippedValues counts
// the values passed over because their numbers exist, and SkippedFor is the sequence revision that
// holds the last of them (the event of the issue names the same revision in a sentence).
type NextNumber struct {
	Number        string
	Value         int64
	SkippedValues int64
	SkippedFor    *ConfigRef
}

// NextPeriod is the period after the one NumbersAt falls in. BeginsAt is its first instant, the
// first at which the numbering library names another period for the sequence, and BeginsAtLocal
// the same instant on the clock of the sequence's time zone (RFC 3339 with its offset). First is
// the number an issue at BeginsAt forms if nothing is issued in that period before; FirstRefusal
// stands in its place when none can be formed.
type NextPeriod struct {
	Period        string
	BeginsAt      time.Time
	BeginsAtLocal string
	First         *NextNumber
	FirstRefusal  *Refusal
}

// CounterQuery asks for a page of the company's counters, most recently used first. DocumentType
// narrows to one document type. After and Limit page as every list does.
type CounterQuery struct {
	DocumentType string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q CounterQuery) Validate() error {
	if q.DocumentType != "" && !documentTypeCode(q.DocumentType) {
		return schema("/document_type")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// CounterState is the counter of a document type in a period: the last value issued and when.
// Period is the numbering library's key (2026, 2026Q4, 202612, 20261202), empty for a counter that
// never resets.
type CounterState struct {
	DocumentType string
	Period       string
	LastValue    int64
	UpdatedAt    time.Time
}

// CounterPage is a page of a CounterQuery.
type CounterPage struct {
	Counters []CounterState
	Next     string
}

// IssuedNumberQuery asks for a page of the company's issued numbers, most recently issued first.
// Number keeps the one number with that text. BusinessRef keeps the number of a business reference
// and needs DocumentType (a reference has one number per document type). DocumentType, Period and
// SequenceID narrow the list.
type IssuedNumberQuery struct {
	Number       string
	DocumentType string
	BusinessRef  string
	Period       string
	SequenceID   string
	After        string
	Limit        int
}

// Validate checks the closed contract.
func (q IssuedNumberQuery) Validate() error {
	switch {
	case q.Number != "" && !documentNumber(q.Number):
		return schema("/number")
	case q.DocumentType != "" && !documentTypeCode(q.DocumentType):
		return schema("/document_type")
	case q.BusinessRef != "" && !kernel.ValidIdentifier(q.BusinessRef):
		return schema("/business_ref")
	case q.BusinessRef != "" && q.DocumentType == "":
		return schema("/document_type")
	case q.Period != "" && !periodKey(q.Period):
		return schema("/period")
	case q.SequenceID != "" && !ValidConfigID(q.SequenceID):
		return schema("/sequence_id")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// IssuedNumber is the record of one issued number: what it numbers (the business reference of the
// document type), from which counter value of which period, by which sequence revision, and who
// issued it when under which authority epoch.
type IssuedNumber struct {
	Number         string
	DocumentType   string
	Period         string
	Value          int64
	BusinessRef    string
	Sequence       ConfigRef
	IssuedBy       kernel.ActorRef
	AuthorityEpoch int64
	IssuedAt       time.Time
}

// IssuedNumberPage is a page of an IssuedNumberQuery.
type IssuedNumberPage struct {
	Numbers []IssuedNumber
	Next    string
}

// DocumentNumberQuery asks which numbers documents have: what a page that shows the IDs of orders, contracts or
// purchase orders needs to show their numbers in their place, without reading each. Refs are 1 to kernel.MaxAsked
// references, each once, written <document type>:<business reference>: a code of the catalogue, and everything after
// the first colon as the context that took the number named the document — its ID (a sales order's and its proforma
// invoice's the order's, an invoice's and a packing list's their document set's), <quote ID>:<business revision> for a
// quote, and what TRD makes of both IDs for an order amendment. A quote named by its ID alone is asked for the number of
// its newest numbered revision, of the first LastAskedRevision of them: what a page shows of it that knows no revision.
type DocumentNumberQuery struct {
	Refs []string
}

// LastAskedRevision is the last business revision of a quote whose number a DocumentNumberQuery finds by the quote's ID.
const LastAskedRevision = 99

// Documents returns the documents the query names, in its order, or refuses it: SCHEMA_INVALID at /ref for references
// that are none, too many, repeated or not of the form, INVALID_KNOWN_VALUE at the reference whose document type the
// catalogue does not have.
func (q DocumentNumberQuery) Documents() ([]NumberedDocument, error) {
	invalid := kernel.Reject(kernel.CodeSchemaInvalid, "/ref",
		fmt.Sprintf("1 to %d references <document type>:<business reference>, each once", kernel.MaxAsked))
	if len(q.Refs) < 1 || len(q.Refs) > kernel.MaxAsked {
		return nil, invalid
	}
	out := make([]NumberedDocument, len(q.Refs))
	for i, ref := range q.Refs {
		documentType, businessRef, found := strings.Cut(ref, ":")
		switch {
		case !found || !kernel.ValidIdentifier(businessRef) || slices.Contains(q.Refs[:i], ref):
			return nil, invalid
		case !DocumentTypeKnown(documentType):
			return nil, kernel.Reject(kernel.CodeInvalidKnownValue, fmt.Sprintf("/ref/%d", i),
				"Not a document type of the catalogue GET /api/brant/v1/pol/document_types")
		}
		out[i] = NumberedDocument{DocumentType: documentType, BusinessRef: businessRef}
	}
	return out, nil
}

// DocumentNumbers is the answer to a DocumentNumberQuery: the numbers the company issued for the asked documents, in the
// order of document type and business reference, each as it was asked: that of a quote named by its ID is the ID. A
// document that is not in it has no number.
type DocumentNumbers struct {
	Numbers []DocumentNumber
}

// DocumentNumber is the number of a document, and when it was issued.
type DocumentNumber struct {
	DocumentType string
	BusinessRef  string
	Number       string
	IssuedAt     time.Time
}

// NumberIssueCheck is what a number.issue that names a document type and no sequence would answer
// now for a business reference, decided by the functions the command decides with and issuing
// nothing: Number, the number the reference has, or Next, the number the type's rule in force
// would issue, with Sequence the revision that issued or would issue; or Refusal, the command's
// rejection — no rule in force, several, the rule exhausted — at /args/document_type, with what a
// person does about it. A context whose command takes a number of the type states with it whether
// that command would be refused for the number (TRD's order.check). It does not say whether the
// caller may issue numbers: that is the command's authorization (number.issue).
type NumberIssueCheck struct {
	DocumentType string
	BusinessRef  string
	At           time.Time
	Number       string
	Next         string
	Sequence     *ConfigRef
	Refusal      *Refusal
}

// NumberingQueries are the reads of the numbering page (pol.read).
type NumberingQueries interface {
	// DocumentTypeScheme returns the catalogue with the company's sequences, audited as
	// document_type.list.
	DocumentTypeScheme(ctx context.Context) (DocumentTypeScheme, error)
	// PreviewNumber returns what revision of the number sequence id produces now, audited as
	// number_sequence.preview. An unknown sequence or revision is NOT_FOUND.
	PreviewNumber(ctx context.Context, id string, revision int64) (NumberPreview, error)
	// ListCounters returns a page of the counters, audited as number_counter.list.
	ListCounters(ctx context.Context, q CounterQuery) (CounterPage, error)
	// ListIssuedNumbers returns a page of the issued numbers, audited as issued_number.list.
	ListIssuedNumbers(ctx context.Context, q IssuedNumberQuery) (IssuedNumberPage, error)
	// ListDocumentNumbers returns the numbers of the asked documents, audited as document_number.list.
	ListDocumentNumbers(ctx context.Context, q DocumentNumberQuery) (DocumentNumbers, error)
	// CheckNumberIssue returns what a number.issue for businessRef that names documentType and no
	// sequence would answer now, issuing nothing, audited as number.check.
	CheckNumberIssue(ctx context.Context, documentType, businessRef string) (NumberIssueCheck, error)
	// ResolveNumbers returns those of numbers the caller's company issued, by their text, with what each
	// was issued for; texts that are no number of the company are absent. EVD asks it which document a
	// message names (Context Map R95). It needs no permission beyond an active grant. Ask before opening
	// your own transaction.
	ResolveNumbers(ctx context.Context, numbers []string) (map[string]NumberedDocument, error)
}

// MaxResolvedNumbers bounds the texts of one ResolveNumbers.
const MaxResolvedNumbers = 500

// NumberedDocument is what an issued number was issued for: its document type and business reference.
type NumberedDocument struct {
	DocumentType string
	BusinessRef  string
}

// documentTypeCode reports whether s has the form of a document type code. A filter is not held
// to the register: a counter of a type that was registered once is still a counter.
func documentTypeCode(s string) bool {
	if len(s) < 1 || len(s) > 40 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if (s[i] < 'a' || s[i] > 'z') && (s[i] < '0' || s[i] > '9') && s[i] != '_' {
			return false
		}
	}
	return true
}

// documentNumber reports whether s has the form of a document number.
func documentNumber(s string) bool {
	if len(s) < 1 || len(s) > 64 || s[0] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < 'A' || s[i] > 'Z') && (s[i] < '0' || s[i] > '9') && s[i] != '-' {
			return false
		}
	}
	return true
}

// periodKey reports whether s has the form of a counter's period (the CHECK of the table).
func periodKey(s string) bool {
	if len(s) > 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < 'A' || s[i] > 'Z') && (s[i] < '0' || s[i] > '9') {
			return false
		}
	}
	return true
}
