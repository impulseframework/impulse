-- The driver writes StartedAt and EndedAt with the database's commit time
-- (spanner.CommitTimestamp in a mutation, PENDING_COMMIT_TIMESTAMP() in DML), never with
-- the application's clock, so a host clock that runs ahead of Spanner's cannot be refused
-- as a timestamp in the future. Such a write needs allow_commit_timestamp on the column:
-- without it the driver's writes fail. ExpiresAt is the caller's deadline, written as
-- given, and stays a plain TIMESTAMP.

CREATE TABLE SessionImpersonations (
    SessionId        STRING(36) NOT NULL,
    ActorUsername    STRING(MAX) NOT NULL,
    ActorUserId      STRING(36),
    ActorRealm       STRING(MAX),
    SourceSessionId  STRING(36),
    PrincipalKind    STRING(16) NOT NULL,
    PrincipalUserId  STRING(MAX),
    PrincipalUsername STRING(MAX),
    PrincipalRole    STRING(MAX),
    Mask             STRING(MAX),
    Reason           STRING(MAX),
    StartedAt        TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
    ExpiresAt        TIMESTAMP NOT NULL,
    EndedAt          TIMESTAMP OPTIONS (allow_commit_timestamp = true),
    EndReason        STRING(16),
    CONSTRAINT CK_SessionImpersonationsSessionId CHECK (REGEXP_CONTAINS(SessionId, r'^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')),
    CONSTRAINT CK_SessionImpersonationsPrincipalKind CHECK (PrincipalKind IN ('User', 'Role')),
) PRIMARY KEY (SessionId);

CREATE INDEX SessionImpersonations_ActorUsername_idx
    ON SessionImpersonations
    (ActorUsername, StartedAt DESC);

CREATE INDEX SessionImpersonations_PrincipalUserId_idx
    ON SessionImpersonations
    (PrincipalUserId, StartedAt DESC);

-- Nothing in the session library reads this index. It is what lets a list of the records
-- be filtered by the username of the person a session is held as.
CREATE INDEX SessionImpersonations_PrincipalUsername_idx
    ON SessionImpersonations
    (PrincipalUsername, StartedAt DESC);
