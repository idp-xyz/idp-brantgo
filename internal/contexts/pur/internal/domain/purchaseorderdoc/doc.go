// Package purchaseorderdoc renders and binds the paper a supplier is sent with a purchase order (采购订单单证, S8
// round 2; command purchase.commitment.document.generate). A document is of one revision of one purchase
// commitment, in one language: a commitment has at most one per revision and language, made while that revision
// is in force, and it never changes. It is rendered from what that revision sealed (package draft: the draft's
// document at revision 1, the applied change's after) and from the few facts the sealed document names by
// reference only: who we are, who the supplier is, the names of the goods, the terms of payment and of trade.
//
// # purchase-text/0.1.0
//
// The one renderer, in en and zh-CN, which say the same. The title, a blank line, the template's sections in its
// order separated by blank lines, and a final line break; a section with nothing to say is left out. The goods,
// totals, terms and days are printed by package kernel/paper, as every paper of ours prints them:
//
//	buyer       Buyer: <legal name>
//	            <address>
//	            Registration: <registration no> | Country: China
//	supplier    Supplier: <name>
//	            <address>                                                  (when PTY holds one)
//	            Country: China
//	identity    Number: <number>
//	            Revision: 2, replaces revision 1 of <day>                  (from revision 2)
//	            Date: <day>
//	lines       Goods (amounts in CNY, unit prices including tax):         (package paper, Purchase)
//	            No. | Item | Your item | Description | Quantity | Unit price | Tax rate | Net | Tax | Total | Delivery
//	totals      Net: CNY 76,106.19
//	            Tax: CNY 9,893.81
//	            Total: CNY 86,000.00
//	terms       Terms: FOB Shanghai, China (Incoterms 2020)
//	            <responsibility note>
//	delivery    Delivery: on the day stated for each line (Asia/Shanghai), goods ready at CNSHA
//	payments    Payment terms:
//	            30% on confirmation of the order
//	            70% within 30 calendar days after shipment
//	clauses     Clauses:
//	            1. <clause>
//	signatures  Signatures:
//	            Buyer: <legal name>
//	            Supplier: <name>
//	notes       <footer note>
//
// # What is not on it
//
// The sealed document is ours: it names the customer, their order, the costing, what each line is allocated to
// and why this supplier was chosen. None of that is the supplier's to know, and none of it is printed: the
// quantity is what is bought, without saying which part is for an order and which is beyond it. Nor are our IDs,
// the revisions of our records and their hashes: the binding keeps those (Binding), not the paper.
//
// # Amounts
//
// Every amount is a sealed one. Nothing is added up here but to prove it: the lines' net, tax and gross amounts
// are the totals, or the document is refused.
package purchaseorderdoc
