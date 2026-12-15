-- Teacher review of flagged or revised generated problems (PROBLEM_REVIEW_ENABLED).
-- Idempotent: migrations run on every start.
ALTER TABLE problems DROP CONSTRAINT IF EXISTS problems_status_check;
ALTER TABLE problems ADD CONSTRAINT problems_status_check
    CHECK (status IN ('DRAFT', 'VERIFYING', 'PENDING_REVIEW', 'PUBLISHED', 'FAILED'));
