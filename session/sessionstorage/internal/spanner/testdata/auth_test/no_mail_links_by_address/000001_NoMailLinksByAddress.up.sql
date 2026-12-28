-- Test-only: the mail links table without its index by address, as an application that
-- did not add it would have it.
DROP INDEX SessionMailLinksByNormalizedEmail;
