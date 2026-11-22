-- 0003_parent_aliases.sql
-- WhatsApp addresses the same person by more than one id: the phone-number JID
-- (628…@s.whatsapp.net) and, on newer clients, a privacy LID (…@lid). Groups and
-- DMs can expose different forms for the same parent, so one parent row may carry
-- additional exact-match identifiers. Matching stays exact — no fuzzy matching.
ALTER TABLE parents ADD COLUMN alt_wa_ids TEXT NOT NULL DEFAULT '[]';
