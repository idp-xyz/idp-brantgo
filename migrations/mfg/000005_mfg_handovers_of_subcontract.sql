-- MFG (S8, 2026-12-22): material.handover is a command people send, and the read of a subcontract order shows the
-- material handed over under it, oldest first. No column changes: a handover is append-only.

CREATE INDEX material_handover_of_subcontract
    ON brant_mfg.material_handover (tenant_id, company_id, subcontract_id, recorded_at, movement_id);
