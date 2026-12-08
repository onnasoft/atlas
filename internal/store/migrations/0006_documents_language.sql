-- Language of each document (primary subtag, "es"), taken from the page's lang attribute.
-- Empty for documents stored before this change until they are downloaded again.
ALTER TABLE documents ADD COLUMN language TEXT NOT NULL DEFAULT '';
CREATE INDEX documents_language ON documents (language);
