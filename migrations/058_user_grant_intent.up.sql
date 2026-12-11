-- Migration 058: drop user_grant_included_services.
-- A granted_permission_sets element may now hold an "intent" ("full" or "read_only") instead of
-- capability IDs. Intents resolve at read time through servicescope.ResolveGrant, which is the
-- only place the services of a grant are derived; the view would be a second copy of that rule.
-- No grant data is rewritten.
DROP VIEW user_grant_included_services;
