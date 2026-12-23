-- What the outside may know and this database does not: the list to work through when a restore lost the last
-- minutes or hours, before anybody works again (ops/runbook-recovery.md, section 5):
--
--   site.sh <site> exec -T db psql -U postgres -d brant -f /opt/brant/postgres/after-restore.sql
--
-- The lost objects cannot be named: this database never heard of them. The list names what was under way in
-- the last hours it holds (-v hours=4), because the next step of those objects may have been taken in the
-- lost time, and the last thing known of every counter, mail account and bank account, because everything
-- outside that is later is missing here. It only reads. Times are UTC unless PGTZ says otherwise.
\set QUIET on
\set ON_ERROR_STOP on
\if :{?hours} \else \set hours 4 \endif
\pset null ''
\pset footer off

CREATE TEMP VIEW known_step AS
SELECT 'ai' AS context, tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_ai.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'auth', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_auth.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'cat', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_cat.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'clm', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_clm.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'cnx', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_cnx.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'crm', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_crm.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'cst', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_cst.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'evd', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_evd.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'ext', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_ext.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'ful', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_ful.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'ico', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_ico.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'inq', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_inq.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'mfg', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_mfg.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'pol', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_pol.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'pty', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_pty.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'pur', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_pur.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'qlt', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_qlt.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'ref', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_ref.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'stk', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_stk.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'stl', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_stl.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'sup', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_sup.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'trd', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_trd.audit_event WHERE outcome = 'succeeded'
UNION ALL SELECT 'tsk', tenant_id, company_id, actor_kind, actor_id, command, object_id, recorded_at FROM brant_tsk.audit_event WHERE outcome = 'succeeded';

\echo '1. This database ends here. Whatever was done later is not in it.'
SELECT max(recorded_at) AS last_step_known, pg_last_xact_replay_timestamp() AS restored_up_to FROM known_step;

\echo '2. Rights. What was taken from somebody in the lost time is in force again: repeat it (brant-admin) before'
\echo '   anybody signs in, then what was given. The last changes known, the latest first:'
SELECT tenant_id, company_id, actor_id, actor_kind, active, changed_at FROM brant_auth.actor_grant ORDER BY changed_at DESC, 1, 2, 3 LIMIT 20;

\echo '3. Document numbers. In the lost time more were issued and printed; they would be issued again to other'
\echo '   documents. For each line decide how many that can have been, rather too many, and run the command with it'
\echo '   (it says what it would do; -apply does it). A type of document that is not here had no number yet.'
SELECT c.tenant_id, c.company_id, c.document_type, c.period, n.document_number AS last_number, n.issued_at, d.issued AS issued_in_the_last_day,
       format('brant-admin counter -tenant %s -company %s -type %s -to %s -reason "..."', c.tenant_id, c.company_id, c.document_type,
              c.last_value + greatest(10, d.issued)) AS command
FROM (SELECT DISTINCT ON (tenant_id, company_id, document_type) * FROM brant_pol.number_counter
      ORDER BY tenant_id, company_id, document_type, updated_at DESC) c
LEFT JOIN brant_pol.issued_number n ON (n.tenant_id, n.company_id, n.document_type, n.period, n.sequence_value)
    = (c.tenant_id, c.company_id, c.document_type, c.period, c.last_value)
CROSS JOIN LATERAL (SELECT count(*) AS issued FROM brant_pol.issued_number i
    WHERE (i.tenant_id, i.company_id, i.document_type) = (c.tenant_id, c.company_id, c.document_type)
      AND i.issued_at > (SELECT max(recorded_at) FROM known_step) - interval '1 day') d
ORDER BY 1, 2, 3;

\echo '4. Mails that leave as soon as the mail worker starts. They may have left already: look for the message ID in'
\echo '   the account''s mailbox of sent mails, and cancel what lies there (mail.cancel) before the worker runs.'
SELECT m.tenant_id, m.company_id, m.mail_id, m.account_ref, m.to_addresses, a.released_at, a.released_by_id, m.header_id AS message_id
FROM brant_evd.outgoing_mail m
JOIN brant_evd.outgoing_mail_attempt a ON (a.tenant_id, a.company_id, a.mail_id, a.attempt) = (m.tenant_id, m.company_id, m.mail_id, m.attempt)
WHERE m.status = 'released' ORDER BY 1, 2, a.released_at;

\echo '5. Mail accounts. What lies in the mailbox of sent mails and is later than this left without a trace here;'
\echo '   the people concerned have to know. Received mails are fetched again by themselves.'
SELECT m.tenant_id, m.company_id, m.account_ref, m.address, max(o.sent_at) AS last_sent_known,
       count(*) FILTER (WHERE o.status IN ('sending', 'unknown')) AS sent_with_unknown_result
FROM brant_evd.mail_account m LEFT JOIN brant_evd.outgoing_mail o USING (tenant_id, company_id, account_ref)
WHERE m.sends GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3;

\echo '6. What was under way with customers, suppliers, carriers, insurers and banks: the last step known of every'
\echo '   object of the last hours. Ask the person whether they went further: an offer, an order, a confirmation or a'
\echo '   document that went out is made again here as it was, with a new number, and the other side is told.'
SELECT context, tenant_id, company_id, object_id, last_step, recorded_at, actor_id
FROM (SELECT DISTINCT ON (context, tenant_id, company_id, object_id) context, tenant_id, company_id, object_id, command AS last_step, recorded_at, actor_id
      FROM known_step WHERE context IN ('trd', 'sup', 'pur', 'mfg', 'ful', 'clm', 'stl') AND actor_kind = 'human' AND object_id IS NOT NULL
        AND recorded_at > (SELECT max(recorded_at) FROM known_step) - :hours * interval '1 hour'
      ORDER BY context, tenant_id, company_id, object_id, recorded_at DESC) s
ORDER BY context, tenant_id, company_id, recorded_at DESC;

\echo '7. Submissions to authorities without an end. Look each one up in the authority''s own system before anything is'
\echo '   submitted again; the operation is the reference it was sent with.'
SELECT 'declaration' AS kind, c.tenant_id, c.company_id, c.declaration_id AS object_id, c.status, s.operation_reference AS operation, c.updated_at
FROM brant_cnx.declaration_case c
LEFT JOIN brant_cnx.declaration_submission s ON (s.tenant_id, s.company_id, s.declaration_id, s.submission_no)
    = (c.tenant_id, c.company_id, c.declaration_id, c.submissions)
WHERE c.status IN ('confirmed', 'submitted', 'unknown', 'received', 'accepted')
UNION ALL
SELECT channel || ' by channel', tenant_id, company_id, subject_id, state, operation_id, updated_at
FROM brant_cnx.channel_attempt WHERE state IN ('planned', 'submitted', 'unknown')
ORDER BY 2, 3, 7 DESC;

\echo '8. Money. Compare each account with its statement from this day on: payments that were recorded later are missing'
\echo '   here, and nothing may be paid twice.'
SELECT DISTINCT ON (tenant_id, company_id, bank_account_id) tenant_id, company_id, bank_account_id, number AS last_record, direction,
       bank_reference, value_date, recorded_at, recorded_by_id
FROM brant_stl.fund_record ORDER BY tenant_id, company_id, bank_account_id, recorded_at DESC;

\echo '9. Exports to the general ledger that are not known to be posted, and the last posted one of each target. Compare'
\echo '   with the accounting system: what it took later would be exported, and posted, a second time.'
SELECT tenant_id, company_id, target_system, batch_id, status, period_from, period_until, coalesce(posted_at, released_at, prepared_at) AS since
FROM (SELECT *, row_number() OVER (PARTITION BY tenant_id, company_id, target_system, status = 'posted' ORDER BY posted_at DESC) AS n
      FROM brant_stl.gl_export_batch WHERE status <> 'discarded') b
WHERE status <> 'posted' OR n = 1 ORDER BY 1, 2, 3, since;

\echo '10. Model calls. The service charges calls of the lost time that no budget here knows: compare its usage with the'
\echo '   sum from the last call on. A call that was under way is settled as unknown and charged by itself.'
SELECT tenant_id, company_id, provider, currency, max(reserved_at) AS last_call,
       count(*) FILTER (WHERE state IN ('reserved', 'waiting')) AS under_way,
       count(*) FILTER (WHERE reserved_at > (SELECT max(recorded_at) FROM known_step) - interval '1 day') AS calls_of_the_last_day,
       sum(cost_minor) FILTER (WHERE reserved_at > (SELECT max(recorded_at) FROM known_step) - interval '1 day') AS charged_minor_of_the_last_day
FROM brant_ai.model_call GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4;

\echo '11. The last thing each person did here in the last hours. Tell everybody theirs: what they did later is gone and'
\echo '   has to be done again, first of all what restrained something: a block, a revocation, a lower limit.'
SELECT DISTINCT ON (tenant_id, company_id, actor_id) tenant_id, company_id, actor_id, context, command, object_id, recorded_at
FROM known_step WHERE actor_kind = 'human' AND recorded_at > (SELECT max(recorded_at) FROM known_step) - :hours * interval '1 hour'
ORDER BY tenant_id, company_id, actor_id, recorded_at DESC;
