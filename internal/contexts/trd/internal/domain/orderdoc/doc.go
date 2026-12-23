// Package orderdoc renders an order revision into its export sales contract (S/C) or proforma
// invoice (PI), binds the document to the revision, and keeps the signed copies (WBS S3-15;
// TRD-INV-020; tactical model TRD-AGG-SalesOrder OrderContractDocument, order.document.generate and
// order.document.record_signed; UL TRD-SalesContractDocument; Context Map R46). Python has none of
// it. It reads no store and keeps no state; it follows package document (quote-text/0.1.0) in form.
//
// A document is generated in three steps, so the number and the file either both bind to the
// revision or neither does:
//
//  1. Before its transaction the command reads the order revision, the POL order_document_template
//     revision, the number sequence and the Facts, and calls Prepare at the generation instant.
//     Prepare checks everything but the number and returns a Plan naming the number to request.
//  2. The command asks POL for the number (number.issue with Plan.Number). Its business reference is
//     the order ID, so every revision's S/C carries the order's one contract number, and its PI the
//     order's one PI number (document types order and proforma_invoice); the file name tells the
//     revisions apart.
//  3. Plan.Generate renders the document with that number: the file and the Binding of number,
//     file and template to the order revision and its hash. The command stores the binding, the
//     bytes and its commit evidence in one transaction. Verify checks stored bytes on every read.
//
// A document binds one order revision (TRD-INV-020). Once the order is amended, Current refuses the
// old revision's documents (ORDER_DOCUMENT_STALE): they stay readable, read-only, and the new
// revision needs documents of its own. Sign records a signed or countersigned copy — an EVD file,
// immutable — of a current document; the generated, unsigned bytes are never a signed copy
// (草稿不能冒充已签署件).
//
// # order-text/0.1.0
//
// UTF-8 without a byte order mark, "\n" line breaks, the template's title, a blank line, the
// template's sections in its order separated by blank lines, and a final "\n" (at most 1 MiB):
//
//	seller      Seller: <legal name>
//	            <address>
//	            Registration: <registration no> | Country: <country>
//	buyer       Buyer: <customer name>
//	            <buyer address, else billing address>
//	            Contact: <contact name>
//	identity    Number: <number>
//	            Order: <order_id> r<order_revision>
//	            Order SHA-256: <order hash>
//	            Quote: <quote number> (<quote_id> r<business_revision>) | Acceptance: <acceptance_id>
//	            (an opening order, brought in from an old system, has in its place
//	            Original order: <old number> of <contract date>
//	            Quantities and amounts: what was still open of it at <cutoff>, or as amended since)
//	            Amendment: <amendment_id> of r<previous revision>          (a revision after the first)
//	            Date: <generation instant, UTC>
//	            Not a commercial invoice or a tax invoice.               (a PI)
//	lines       Lines (amounts in <currency code>):
//	            <line_id> | <item> | <specification> | <quantity> <unit> | price <unit_price> per <price_basis_quantity> <unit> | discount <discount_ratio> | net <amount> | tax <amount> | total <amount>
//	            charge <charge_id> | <obligation_key> | <inclusion> | net <amount> | tax <amount> | total <amount>
//	totals      Currency: <code>
//	            Net: <amount> | Tax: <amount> | Total: <amount>
//	terms       Terms: <incoterm> <edition> | <responsibility note>
//	            Named place: <place> | Trade terms: <id> r<revision>
//	delivery    Delivery: <date> | <milestone> | <time zone>
//	            (a lead time: <days> <day basis> days after <anchor id> r<revision> | calendar <id> r<revision> | <milestone> | <time zone>)
//	payments    Payment plan (planned amounts, not receipts):
//	            <stage_id> | <percent>% | <amount> | <trigger> | <days> <day basis> days[ | calendar <id> r<revision>][ | <instrument>]
//	            (of an opening order whose plan was stated stage by stage: <percent>% of the original order)
//	clauses     Clauses:
//	            1. <clause>
//	law         Legal terms: <id> r<revision>
//	            Governing law: <governing_law> | CISG: <applies or excluded>
//	            Contract formation: acceptance effective on arrival | <CISG Art. 18(2), 23 or PRC Civil Code Art. 137, 483, 484>
//	            Disputes: arbitration | <institution> | seat <seat> | language <language>
//	            (or) Disputes: litigation | <court>
//	signatures  Signatures (this generated copy is unsigned; signed copies are recorded as evidence):
//	            Seller: <legal name>
//	            Buyer: <customer name>
//	notes       <footer note>
//
// Lines in line_id order and charges in charge_id order (the revision's), payment stages in the
// plan's order. Amounts are the revision's minor-unit integers printed in major units with the
// currency's minor digits ("928.00"); quantities, prices and ratios as the revision holds them
// (shortest exact decimals); instants in UTC as stored.
//
// Sections: an S/C lists seller, buyer, identity, lines, totals, terms, delivery, payments, clauses,
// signatures and notes once each, and may list law; a PI lists seller, buyer, identity, lines,
// totals, terms, delivery, payments and notes, and may list clauses and law. A template that lists
// clauses has 1–50 of them; one that does not has none.
//
// The law section prints the legal terms the order revision carries (WBS S3-17, F-02: 适用法律与争议解决
// 条款) — the source quote revision's sealed legal terms, copied by the order's snapshot and never
// read from POL's current revision — in the lines the quote's formal document printed them
// (document.LegalLines, quote-text/0.2.0). A template prints the law section exactly when the
// revision carries legal terms (REFERENCE_INVALID at /template/sections otherwise): a contract never
// leaves out the legal terms its order binds, and never prints terms it does not bind.
//
// # order-text/0.2.0
//
// order-text/0.1.0 with one more section, bank, which every template of it lists: where the customer pays
// (bank.go). The template names the company's receiving accounts, one per currency (POL
// OrderDocumentTemplate.BankAccounts); the document prints the one in the order's currency as it is in force
// when the document is prepared, and names its revision. The printed bytes are the document: a later
// revision of the account changes none of them.
//
//	bank        Bank details for payment by bank transfer:
//	            Beneficiary: <the account holder's name as the bank writes it>
//	            Bank: <bank name>
//	            Bank address: <address>                                   (when the account states one)
//	            SWIFT/BIC: <BIC>
//	            Account number: <account number>
//	            Currency: <code>
//	            Intermediary bank: <bank name> | SWIFT/BIC: <BIC>         (when the account states one)
//	            Bank account record: <id> r<revision>
//	            Paid to this account: <stage_id> (<percent>%)[; ...]              (when other stages are not)
//	            Not paid to this account: <stage_id> (<percent>%, <instrument>)[; ...]
//
// A payment stage says what the customer pays it by. One by a letter of credit or a collection (D/P, D/A) is
// paid through the banks, on the documents; money for it sent to the account is a payment nobody expects. An
// order whose stages are all of that kind asks for no transfer, so its documents print no account and say so:
//
//	bank        Bank details: this document asks for no bank transfer.
//	            Paid through the banks: <stage_id> (<percent>%, <instrument>)[; ...]
//
// # order-text/0.3.0
//
// The sections of order-text/0.2.0 as the customer needs them, and none of our IDs, revisions, hashes, codes
// and instants: those stay in the binding and the commit evidence, which also says which revision of the
// bank account the document printed (BankAccountOf), for 0.2.0 and 0.3.0 alike. Goods, charges, totals,
// terms, delivery, payment terms and legal terms are printed as quote-text/0.5.0 prints a quote's (package
// document, words.go). The other sections:
//
//	seller      Seller: <legal name>
//	            <address>
//	            Registration: <registration no> | Country: China
//	buyer       (as 0.1.0)
//	identity    Number: <number>
//	            Version: <order_revision>                                (above 1)
//	            Date: <day of the generation>
//	            Sales contract: <the order's number>[ of <day>]          (a PI, once the order has its number)
//	            Quotation: <quote number>                                (none for an opening order)
//	            Buyer's order number: <number>                           (when the acceptance states one)
//	            Original order: <old number> of <contract date>          (an opening order, and the next line)
//	            Quantities and amounts: what was still open of it at 2026-10-31 24:00 (Asia/Shanghai), or as amended since
//	            Amendment: <its number> of <day it was applied>          (a revision after the first)
//	            Not a commercial invoice or a tax invoice.               (a PI)
//	payments    Payment terms:
//	            30% | USD 288.00 | on confirmation of the order
//	            (of an opening order whose plan was stated stage by stage: 30% of the original order | USD 0.00 | settled)
//	bank        (as 0.2.0 without "Bank account record", and a stage by its share and words:)
//	            Paid to this account: 30% on confirmation of the order[; ...]          (when other stages are not)
//	            Not paid to this account: 70% after shipment, by irrevocable letter of credit[; ...]
//	signatures  Signatures:
//	            Seller: <legal name>
//	            Buyer: <customer name>
//	notes       <footer note>                                            (left out when blank)
//
// A settled stage of an opening order asks for no money: the section bank does not name it, and prints no
// account when it was the only one paid by a transfer.
//
// A day is counted in the time zone of the number sequence the document is numbered from (POL
// NumberSequence.TimeZone, the zone in which the year of the number is counted), so number and date never
// disagree about the year. The day of the sales contract is the one its newest paper up to this revision
// prints (Binding.Printed: before 0.3.0 the UTC day of its instant), and none while it has no paper. An
// amendment applied before amendments were numbered is called 1, 2, 3 in the order they were applied.
//
// Only language en (DEPENDENCY_NOT_SUPPORTED otherwise), as quote-text/0.1.0. Refusals point into the
// inputs: the revision at /revision, the template at /template/<member>, the facts at
// /facts/<member>, the number at /number.
package orderdoc
