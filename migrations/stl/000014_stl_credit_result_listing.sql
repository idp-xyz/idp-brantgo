-- STL (the workbench's pages 客户信用 and 订单损益, owner 2026-12-21: "做缺读取接口的那几个页面"): the order and the
-- filters of customer_credit.list, credit_limit_request.list, credit_reservation.list, credit_decision.list and
-- order_result.list. Each returns the objects of one company the caller sees, a page at a time, most recently changed
-- first; the page boundary is the pair (an instant the read by ID shows the caller, ID). No column changes. A limit
-- request, a reservation and a decision store no updated_at: each records the instant of every transition it makes,
-- and the last of them is the expression these indexes are on — a request's decision else its request, a
-- reservation's release else its consumption else its reservation, a decision's decision else its opening (an
-- approval that does not yet decide a request or a decision records its instant on the approval only). An order result
-- is listed at its updated_at once it was reviewed (its last review, closing or reopening, which order_result.get
-- shows), and at the Unix epoch while it is at version 0 (made by a charge of its order, an instant its reader need
-- not see). A customer's credit is listed at the publication of its latest limit version, read through the version's
-- primary key; no index serves that order (it spans two tables), and the roots of a company are few. Indexes only.
--
-- Found through earlier indexes: the customer of a limit request, a reservation and a decision (credit_limit_request_party,
-- credit_reservation_party, credit_decision_party, 000001), a decision's order (credit_decision_order), a customer's limit
-- versions and approvals and an order result's reviews, last snapshot and reopenings by their primary keys.

CREATE INDEX credit_limit_request_listing
    ON brant_stl.credit_limit_request (tenant_id, company_id, (coalesce(decided_at, requested_at)) DESC, request_id DESC);

CREATE INDEX credit_reservation_listing
    ON brant_stl.credit_reservation (tenant_id, company_id, (coalesce(released_at, consumed_at, reserved_at)) DESC, reservation_id DESC);

-- The reservations of one order, whatever their state (credit_reservation_live holds the live ones only).
CREATE INDEX credit_reservation_order
    ON brant_stl.credit_reservation (tenant_id, company_id, order_id);

CREATE INDEX credit_decision_listing
    ON brant_stl.credit_decision (tenant_id, company_id, (coalesce(decided_at, opened_at)) DESC, decision_id DESC);

CREATE INDEX order_result_listing
    ON brant_stl.order_result (tenant_id, company_id, (CASE WHEN version > 0 THEN updated_at ELSE to_timestamp(0) END) DESC, order_id DESC);

-- The order results whose last closing falls in a period: the closings of the period, then the result's.
CREATE INDEX order_result_snapshot_closed
    ON brant_stl.order_result_snapshot (tenant_id, company_id, closed_at);
