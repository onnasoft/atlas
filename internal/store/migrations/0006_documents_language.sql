-- Idioma de cada documento (subetiqueta principal, "es"), tomado del atributo lang de la página.
-- Vacío en los documentos guardados antes de este cambio hasta que se vuelvan a descargar.
ALTER TABLE documents ADD COLUMN language TEXT NOT NULL DEFAULT '';
CREATE INDEX documents_language ON documents (language);
