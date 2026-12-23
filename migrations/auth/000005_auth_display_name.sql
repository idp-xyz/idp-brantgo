-- foundation/authorization (S8-03, owner 2026-12-22): the name colleagues know an account by. The identity provider names an
-- actor by a code that is never changed and never given to a second person, and every record says who by that code; a page
-- shows the name beside it. It is a person's data: the operator writes it (brant-admin), the people of the same company read
-- it, and it stands in no event, no audit entry and no log. It gives no access, so it leaves the authority epoch alone.
ALTER TABLE brant_auth.actor_grant
    ADD COLUMN display_name text CHECK (char_length(display_name) BETWEEN 1 AND 100);
