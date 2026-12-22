-- PTY (S7-07 standard mail): the mail addresses of a contact (tactical model PTY-AGG-Contact,
-- ContactChannel). They are part of the draft, are confirmed with it and are kept in every confirmed
-- revision; the existing trigger refuses a change outside the draft. EVD files incoming mail to the
-- customer whose confirmed contact holds the sender's address (Context Map R94), and TRD names the
-- addresses a formal document would go to. An address identifies nobody: two contacts, and two
-- customers, may hold the same one, and then a person files the message.

ALTER TABLE brant_pty.contact
    ADD COLUMN emails text[] NOT NULL DEFAULT '{}' CHECK (cardinality(emails) <= 10 AND array_position(emails, NULL) IS NULL);

ALTER TABLE brant_pty.contact_revision
    ADD COLUMN emails text[] NOT NULL DEFAULT '{}' CHECK (cardinality(emails) <= 10 AND array_position(emails, NULL) IS NULL);
