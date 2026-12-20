-- The persona module's tables: the registrations, the sign-in requests and their codes,
-- the access tokens, the signing keys and the sign-in log.

CREATE TABLE PersonaRegistrations (
  ClientId STRING(128) NOT NULL,
  ApplicationClientId STRING(128) NOT NULL,
  Environment STRING(16) NOT NULL,
  PullRequest INT64 NOT NULL,
  RedirectUris ARRAY<STRING(MAX)> NOT NULL,
  Personas STRING(MAX) NOT NULL,
  RegisteredBy STRING(320) NOT NULL,
  RegisteredAt TIMESTAMP NOT NULL,
  ExpiresAt TIMESTAMP NOT NULL,
) PRIMARY KEY (ClientId);

CREATE INDEX PersonaRegistrations_ExpiresAt_idx ON PersonaRegistrations (ExpiresAt);

CREATE TABLE PersonaRequests (
  Id STRING(36) NOT NULL,
  ClientId STRING(128) NOT NULL,
  RedirectUri STRING(MAX) NOT NULL,
  State STRING(MAX) NOT NULL,
  Nonce STRING(MAX) NOT NULL,
  Scopes ARRAY<STRING(MAX)> NOT NULL,
  ResponseType STRING(32) NOT NULL,
  ResponseMode STRING(32) NOT NULL,
  CodeChallenge STRING(128) NOT NULL,
  CodeChallengeMethod STRING(8) NOT NULL,
  LoginHint STRING(254) NOT NULL,
  BrowserHash STRING(64) NOT NULL,
  Subject STRING(254) NOT NULL,
  ActorId STRING(254) NOT NULL,
  Done BOOL NOT NULL,
  AuthTime TIMESTAMP,
  Code STRING(MAX),
  CreatedAt TIMESTAMP NOT NULL,
) PRIMARY KEY (Id);

CREATE UNIQUE NULL_FILTERED INDEX PersonaRequests_Code_idx ON PersonaRequests (Code);

CREATE INDEX PersonaRequests_CreatedAt_idx ON PersonaRequests (CreatedAt);

CREATE TABLE PersonaTokens (
  Id STRING(36) NOT NULL,
  RequestId STRING(36) NOT NULL,
  ClientId STRING(128) NOT NULL,
  Subject STRING(254) NOT NULL,
  Audience ARRAY<STRING(MAX)> NOT NULL,
  Scopes ARRAY<STRING(MAX)> NOT NULL,
  ExpiresAt TIMESTAMP NOT NULL,
) PRIMARY KEY (Id);

CREATE INDEX PersonaTokens_ExpiresAt_idx ON PersonaTokens (ExpiresAt);

CREATE TABLE PersonaKeys (
  Id STRING(36) NOT NULL,
  PrivateKey STRING(MAX) NOT NULL,
  CreatedAt TIMESTAMP NOT NULL,
  Position INT64 NOT NULL,
) PRIMARY KEY (Id);

CREATE TABLE PersonaSignIns (
  Id STRING(36) NOT NULL,
  ClientId STRING(128) NOT NULL,
  ApplicationId STRING(128) NOT NULL,
  Tenant STRING(128) NOT NULL,
  Environment STRING(16) NOT NULL,
  PullRequest INT64 NOT NULL,
  Persona STRING(254) NOT NULL,
  ActorId STRING(254) NOT NULL,
  ActorName STRING(MAX) NOT NULL,
  ActorEmail STRING(320) NOT NULL,
  SignedInAt TIMESTAMP NOT NULL,
) PRIMARY KEY (Id);

CREATE INDEX PersonaSignIns_ClientId_SignedInAt_idx ON PersonaSignIns (ClientId, SignedInAt DESC);
