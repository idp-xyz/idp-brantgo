-- INQ: rfq.confirm_scope may settle the open questions of the draft (unresolved_fields). The confirmed RFQ keeps the
-- texts of the questions the confirming human had answered; confirmed_by and confirmed_at say who and when. The column
-- is empty for a draft, for an RFQ confirmed without open questions and for every RFQ confirmed before.

ALTER TABLE brant_inq.customer_rfq
    ADD COLUMN settled_questions text[] NOT NULL DEFAULT '{}' CHECK (cardinality(settled_questions) <= 200),
    ADD CONSTRAINT customer_rfq_settled_check CHECK (cardinality(settled_questions) = 0 OR authority_epoch IS NOT NULL);
