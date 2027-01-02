-- +goose Up
-- Identidade de contato nunca é vazia. O índice único de 00007 aceita '' como
-- qualquer outro valor: a segunda pessoa sem identificação encontrava a
-- identidade vazia da primeira e caía no mesmo contato e na mesma conversa.
--
-- NOT VALID de propósito: vale para toda linha nova ou alterada e não toca nem
-- confere as que já existem. As identidades vazias antigas são decididas por pessoa, não
-- por migração; depois de tratadas, VALIDATE CONSTRAINT fecha o assunto.
ALTER TABLE contact_identities
    ADD CONSTRAINT contact_identities_identifier_not_empty
    CHECK (btrim(identifier) <> '') NOT VALID;

-- +goose Down
ALTER TABLE contact_identities
    DROP CONSTRAINT IF EXISTS contact_identities_identifier_not_empty;
