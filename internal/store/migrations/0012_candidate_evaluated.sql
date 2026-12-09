-- When a person closed a query: all the results it returned were graded. Separate from status, so an
-- approved query stays approved for the report.
ALTER TABLE candidate_queries ADD COLUMN evaluated_at TIMESTAMPTZ;
