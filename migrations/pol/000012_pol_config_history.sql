-- POL (S7-11, second round): the history of a configuration. config.get states, with a
-- configuration's revisions, the commands that changed it: who saved, published, retired or
-- discarded, when, and the reason given. Those are the succeeded rows of POL's audit trail for the
-- configuration, which the command ledger writes in each command's transaction. The trail also
-- holds a row for every audited read, so the rows of one configuration are found through an index
-- of the succeeded ones alone. No column changes.

CREATE INDEX audit_event_config_history
    ON brant_pol.audit_event (tenant_id, company_id, object_id, seq)
    WHERE outcome = 'succeeded';
