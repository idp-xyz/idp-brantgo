// Package document renders a frozen quote revision into its formal document and plans the
// formalization that seals it (WBS S3-04, TRD-INV-009 and TRD-INV-016; Python V0.50
// t03_candidate/document.py, renderer quote-text/0.1.0, and brant_core/foundation.py
// document_render for plain-text templates). It reads no store and keeps no state.
//
// Six renderers print a quote: quote-text/0.1.0 (Python's) and 0.2.0 (with legal terms) print
// amounts in minor units; 0.3.0 and 0.4.0 are the same two in the currency's units; 0.5.0 and 0.6.0
// are the same two in the words a customer reads. The template a quote names decides, so what was
// rendered keeps its bytes.
//
// A formalization (quote.activate, quote.replace) runs in three steps, so the number and the file
// either both bind to the revision or neither does:
//
//  1. Before its transaction the command reads the frozen revision, the POL template revision and
//     the Facts, and calls Prepare. Prepare checks everything that does not depend on the number,
//     the size of the document included, and returns a Plan naming the number to request.
//  2. The command asks POL for the number (number.issue with Plan.Number). POL keeps the number of a
//     business reference, so a retry after a rollback gets the same number back; a revision that is
//     never formalized leaves a gap.
//  3. Plan.Formalize renders the document with that number: the file (name, MIME type, bytes,
//     SHA-256) and the Binding of number, file and template to the revision. The command stores
//     the binding, the bytes and its commit evidence (Binding.Entries plus its own entries) in one
//     transaction; any failure rolls all of it back. On every later read Verify checks the stored
//     bytes against their binding.
//
// The document is a function of the business-hashed commercial document, the template revision
// (pinned by its content hash in the dependency manifest), the number and the Facts: Prepare
// refuses a stored document that is not its own normalized canonical form, so two revisions with
// one business hash render the same bytes.
//
// # quote-text/0.1.0
//
// UTF-8 without a byte order mark, "\n" line breaks, the template's title, a blank line, the ten
// sections in the template's order separated by blank lines, and a final "\n" (at most 1 MiB):
//
//	issuer     Issuer: <legal name>
//	           <address>
//	recipient  Customer: <name>
//	           <address>
//	           Contact: <name>
//	identity   Number: <number>
//	           Quote: <quote_id> r<business_revision>
//	           Business SHA-256: <business_hash>
//	lines      Lines (all amounts in currency minor units):
//	           <line_id> | <item> | <specification> | <quantity> <unit> | price <unit_price> per <price_basis_quantity> | discount <discount_ratio> | net <minor> | tax <minor> | payable <minor>
//	           charge <charge_id> | <obligation_key> | <inclusion> | net <minor> | tax <minor> | payable <minor>
//	totals     Currency: <code> | minor digits: <n>
//	           Net: <minor> | Tax: <minor> | Payable: <minor>
//	terms      Terms: <incoterm> <edition> | <responsibility note>
//	           Named place: <place> | Scope: <id> r<revision>
//	delivery   Delivery: <date> | <milestone> | <time zone>
//	payments   Payment plan (minor units; not receipts):
//	           <stage_id> | <percent>% | <amount minor> | <trigger> | <days> <day basis> days | calendar <id> r<revision>
//	validity   Commercial issue: <issued_at>
//	           Expires exclusively: <expires_at>
//	notes      <customer notes>
//	           <footer note>
//
// Lines come in line_id order (code points), charges and payment stages in the document's order.
// Amounts are the calculation's minor-unit integers, decimals the document's strings and instants
// its UTC strings, all printed as stored: nothing is converted to another time zone, as in Python.
// The bytes are Python's for the same values (golden files in testdata).
//
// Where TRD's model differs from Python's (documented at each Facts member):
//   - Decimals print as the business-hashed document holds them, normalized ("120", not
//     "120.000000"); Python prints the commercial document it is given, which before
//     normalization keeps the author's form.
//   - The customer address is the buyer address, else the billing address, of the party snapshot;
//     Python's quote names exactly one address of either role.
//   - Scope is the trade terms revision, and the named place the trade terms' named place: TRD's
//     trade terms carry the Incoterm and the named place's name that Python spread over
//     trade_terms_ref, trade_scope_ref and named_place_ref (TRD's named_place_ref is a location
//     no Brant context names). The delivery is the document's own (data.delivery), as in Python.
//   - Beyond Python's forms: a payment stage without a day basis counts calendar days (POL), one
//     without a calendar prints no calendar part, and a lead-time delivery prints
//     "<days> <day basis> days after <anchor id> r<revision> | calendar <id> r<revision>" in
//     place of the date. A stage paid by a letter of credit or a collection (S8-01) prints its
//     instrument as a last part; every other stage prints as it did.
//   - Only language en: Python's renderer has no zh-CN layout (DEPENDENCY_NOT_SUPPORTED).
//
// # quote-text/0.2.0
//
// quote-text/0.1.0 with an eleventh section, legal_terms, which a template lists among the others
// (WBS S3-17; G0 F-02): the legal terms the document seals (legalLines). A document that seals legal
// terms is rendered by quote-text/0.2.0 only, and one that seals none by quote-text/0.1.0 only, so
// every document rendered before legal terms existed keeps its renderer and its bytes, and a
// document never drops the legal terms it seals:
//
//	legal_terms  Legal terms: <id> r<revision>
//	             Governing law: <governing_law> | CISG: <applies or excluded>
//	             Contract formation: acceptance effective on arrival | <CISG Art. 18(2), 23 or PRC Civil Code Art. 137, 483, 484>
//	             Disputes: arbitration | <institution> | seat <seat> | language <language>
//	             (or) Disputes: litigation | <court>
//
// # quote-text/0.3.0 and 0.4.0
//
// quote-text/0.1.0 and 0.2.0 as a customer reads them (order-text/0.1.0 prints an order so): amounts
// in the currency's units with its own number of digits ("960.00" USD, "960" JPY, "960.000" KWD),
// the unit after the price basis, and the instants cut to the second (UTC), so the validity printed
// never ends after the one sealed. 0.3.0 lists the ten sections, for a quote without legal terms, and
// 0.4.0 the eleven, for one that seals them, as 0.1.0 and 0.2.0 do. The sections that differ:
//
//	identity   Number: <number>
//	           Quote: <quote_id> r<business_revision>
//	           Business SHA-256: <business_hash>
//	           Date: <issued_at>
//	lines      Lines (amounts in <currency code>):
//	           <line_id> | <item> | <specification> | <quantity> <unit> | price <unit_price> per <price_basis_quantity> <unit> | discount <discount_ratio> | net <amount> | tax <amount> | total <amount>
//	           charge <charge_id> | <obligation_key> | <inclusion> | net <amount> | tax <amount> | total <amount>
//	totals     Currency: <code>
//	           Net: <amount> | Tax: <amount> | Total: <amount>
//	payments   Payment plan (planned amounts, not receipts):
//	           <stage_id> | <percent>% | <amount> | <trigger> | <days> <day basis> days[ | calendar <id> r<revision>][ | <instrument>]
//	validity   Valid until: <expires_at> (exclusive)
//
// # quote-text/0.5.0 and 0.6.0
//
// The quote as its reader needs it, and none of our IDs, revisions, hashes, codes and instants: those stay in
// the binding, the commit evidence and the sealed commercial document. 0.5.0 lists the ten sections, for a
// quote without legal terms, and 0.6.0 the eleven, for one that seals them. words.go prints them, and
// package orderdoc prints an order's goods, totals, terms, delivery, payments and legal terms the same way:
//
//	issuer     Seller: <legal name>
//	           <address>
//	recipient  Customer: <name>
//	           <address>
//	           Contact: <name>
//	identity   Number: <number>
//	           Version: <business_revision>                              (above 1)
//	           Date: <day of issued_at>
//	lines      Goods (amounts in <currency code>):
//	           No. | Item | Description | Quantity | Unit price[ | Discount] | Amount
//	           1 | <sku_id> | <item name> | 10,000 PCS | 1.20[ per 100 PCS][ | 5%] | 11,400.00
//
//	           Charges (amounts in <currency code>):                      (when there are any)
//	           Charge | Basis | Amount
//	           <fee category name> | charged separately <or> included in line <n> | 500.00
//	           (when a line or a charge bears tax, Net | Tax | Total in the place of Amount)
//	totals     Net: USD 11,900.00
//	           Tax: USD 0.00
//	           Total: USD 11,900.00
//	terms      Terms: FOB Shanghai, China (Incoterms 2020)
//	           <responsibility note>
//	delivery   Delivery: 2027-02-15 (Asia/Shanghai), goods ready
//	           (or) Delivery: 45 calendar days after confirmation of the order (Asia/Shanghai), goods ready
//	payments   Payment terms:
//	           30% | USD 3,570.00 | on confirmation of the order
//	           70% | USD 8,330.00 | within 60 calendar days after shipment[, by irrevocable letter of credit]
//	validity   Valid until: 2027-01-31 24:00 (Asia/Shanghai)
//	notes      <customer notes>
//	           <footer note>                                             (a blank one is left out)
//	legal_terms
//	           Governing law: China
//	           CISG: <applies or excluded>
//	           Contract formation: acceptance effective on arrival (<basis>)
//	           Disputes: arbitration by <institution>, seat <seat>, language English
//	           (or) Disputes: litigation before <court>
//
// Lines are numbered in the order the other renderers print them, line_id order, which is the order the
// sales order keeps, so line 2 is line 2 on every paper. A day is counted in the time zone of the number
// sequence the quote names (POL NumberSequence.TimeZone, the zone in which the year of the number is
// counted): number and date never disagree about the year. The validity is the sealed instant expires_at,
// before which the quote stands, in that zone; a midnight is 24:00 of the day before.
//
// Left out because nothing here gives it a name a customer knows: the place of delivery (a location ID;
// the trade terms name their place), the working-day calendar and the unit's name (its code is printed).
//
// Refusals point into the inputs: the stored commercial document by its own JSON Pointers
// ("/calculation", "/data/delivery", "/party_snapshots/customer/addresses"), the template at
// "/template/<member>", the number at "/number" and plain-text values at "/values/<field>".
package document
