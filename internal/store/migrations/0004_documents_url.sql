-- Look up a document by the URL it was downloaded from (to delete it when the page disappears).
CREATE INDEX documents_url ON documents (url);
