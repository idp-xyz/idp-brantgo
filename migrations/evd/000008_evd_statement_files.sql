-- EVD (S8-03): the file types bank statements arrive in. text/csv is a table a bank exports (.csv, .tsv, .txt) in the
-- encoding it was written in; application/xml is an XML document such as camt.053 (.xml). The names are checked by the
-- file rules of EVD's domain. Nothing else changes: a business file is immutable, at most 10 MiB, and an extractor of the
-- AI layer reads neither type (INPUT_PROFILE_UNSUPPORTED).
--
-- The type list is the inline CHECK of 000002. No table is added.

ALTER TABLE brant_evd.business_file DROP CONSTRAINT business_file_mime_type_check;
ALTER TABLE brant_evd.business_file ADD CONSTRAINT business_file_mime_type_check CHECK (mime_type IN ('text/plain', 'text/csv',
    'application/xml', 'application/pdf', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'));
