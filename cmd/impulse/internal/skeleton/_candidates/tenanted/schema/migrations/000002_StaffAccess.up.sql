CREATE TABLE StaffRoles (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role);

CREATE TABLE StaffUserRoles (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  Reason STRING(MAX),
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffUserRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role, UserId);

CREATE INDEX StaffUserRolesByUserId ON StaffUserRoles (UserId, Kind, Axis, DomainId) STORING (StartsAt, EndsAt);

CREATE TABLE StaffRoleGrants (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  Permission STRING(64) NOT NULL,
  Resource STRING(128) NOT NULL,
  Field STRING(128) NOT NULL,
  Condition STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffRoleGrantsKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, Role, Permission, Resource, Field, Condition),
  INTERLEAVE IN PARENT StaffRoles ON DELETE CASCADE;

CREATE TABLE StaffGroups (
  Id STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Name STRING(128) NOT NULL,
  Description STRING(MAX) NOT NULL,
  UpdatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffGroupsKind CHECK (Kind IN ('global', 'domain')),
) PRIMARY KEY (Id);

CREATE UNIQUE INDEX StaffGroupsByName ON StaffGroups (Kind, Axis, DomainId, Name) STORING (Description);

CREATE TABLE StaffGroupMembers (
  GroupId STRING(36) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffGroupMembersGroup FOREIGN KEY (GroupId) REFERENCES StaffGroups (Id),
) PRIMARY KEY (GroupId, UserId);

CREATE INDEX StaffGroupMembersByUserId ON StaffGroupMembers (UserId, GroupId) STORING (StartsAt, EndsAt);

CREATE TABLE StaffGroupRoles (
  GroupId STRING(36) NOT NULL,
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Role STRING(128) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffGroupRolesKind CHECK (Kind IN ('global', 'domain', 'every')),
  CONSTRAINT StaffGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES StaffGroups (Id),
) PRIMARY KEY (GroupId, Kind, Axis, DomainId, Role);

CREATE INDEX StaffGroupRolesByScope ON StaffGroupRoles (Kind, Axis, DomainId, Role) STORING (StartsAt, EndsAt);

CREATE TABLE StaffRecordUserRoles (
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  Role STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
) PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, UserId);

CREATE INDEX StaffRecordUserRolesByUserId ON StaffRecordUserRoles (UserId, Axis, DomainId) STORING (StartsAt, EndsAt);

CREATE TABLE StaffRecordGroupRoles (
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  Role STRING(128) NOT NULL,
  GroupId STRING(36) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CreatedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffRecordGroupRolesGroup FOREIGN KEY (GroupId) REFERENCES StaffGroups (Id),
) PRIMARY KEY (Axis, DomainId, Resource, RecordId, Role, GroupId);

CREATE INDEX StaffRecordGroupRolesByGroupId ON StaffRecordGroupRoles (GroupId);

CREATE TABLE StaffDomainUsers (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  UserId STRING(320) NOT NULL,
  GroupId STRING(36) NOT NULL,
  Role STRING(128) NOT NULL,
  Resource STRING(128) NOT NULL,
  RecordId STRING(MAX) NOT NULL,
  StartsAt TIMESTAMP,
  EndsAt TIMESTAMP,
  CONSTRAINT StaffDomainUsersKind CHECK (Kind IN ('domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId, UserId, GroupId, Role, Resource, RecordId);

CREATE INDEX StaffDomainUsersByGroupId ON StaffDomainUsers (GroupId, UserId);

CREATE TABLE StaffPolicyChanges (
  Kind STRING(16) NOT NULL,
  Axis STRING(128) NOT NULL,
  DomainId STRING(128) NOT NULL,
  ChangedAt TIMESTAMP NOT NULL OPTIONS (allow_commit_timestamp = true),
  CONSTRAINT StaffPolicyChangesKind CHECK (Kind IN ('global', 'domain', 'every')),
) PRIMARY KEY (Kind, Axis, DomainId);
