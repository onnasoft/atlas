-- Buscar un documento por la URL con la que se descargó (para borrarlo cuando la página desaparece).
CREATE INDEX documents_url ON documents (url);
