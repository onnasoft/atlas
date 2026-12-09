-- A person can reject a suggestion. A rejected suggestion is hidden and the assistant does not propose a
-- grade for that result again.
ALTER TABLE ai_suggestions ADD COLUMN rejected BOOLEAN NOT NULL DEFAULT FALSE;
