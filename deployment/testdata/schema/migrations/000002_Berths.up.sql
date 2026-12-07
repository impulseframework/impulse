CREATE TABLE Berths (
  Id STRING(36) NOT NULL,
  HarborId STRING(36) NOT NULL,
) PRIMARY KEY (Id);

CREATE INDEX BerthsByHarbor ON Berths(HarborId);
