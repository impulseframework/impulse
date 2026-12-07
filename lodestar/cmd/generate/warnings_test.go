package generate

import (
	"testing"

	"github.com/impulseframework/impulse/generation"
	"github.com/impulseframework/impulse/generation/generationtest"
	"github.com/impulseframework/impulse/resource"
)

// TestSchemaWarnings pins the schema warnings the generator raises over this
// application: exactly one index warning, DroidReports, the registered demonstration
// that keeps no tenant-leading index while every other bare-tenant resource listing in
// a declared order carries one, and one join-path warning per
// resource that resolves its sector through foreign keys. The set is exact: a new
// bare-tenant resource without its index, or a new join path, shows up here: the typed
// values are the accepted set (generationtest.Warnings). Runs the generator in-process, so
// it regenerates the tree like go generate does, under the module's generation lock.
// Requires the Spanner emulator (podman/docker), like the rest of this module's tests.
//
// Demonstrates: warning.tenant-index, warning.join-path-list.
func TestSchemaWarnings(t *testing.T) {
	generationtest.Warnings(t, NewGenerator, []generation.Warning{
		generation.IndexWarning{Resource: "DroidReport", Table: "DroidReports", TenantColumn: "SectorId", Order: []resource.SortField{{Field: "RecordedAt", Direction: "desc"}}, Index: "CREATE INDEX DroidReportsBySectorIdRecordedAt ON DroidReports(SectorId, RecordedAt DESC)"},
		generation.JoinPathWarning{Resource: "MissionDocument", Table: "MissionDocuments", Column: "MissionId", Path: []resource.BindingHop{{Table: "Missions", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "Refit", Table: "Refits", Column: "ShipId", Path: []resource.BindingHop{{Table: "Ships", JoinColumn: "Id", Column: "HangarId"}, {Table: "Hangars", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "RefitTask", Table: "RefitTasks", Column: "Id", Path: []resource.BindingHop{{Table: "Refits", JoinColumn: "Id", Column: "ShipId"}, {Table: "Ships", JoinColumn: "Id", Column: "HangarId"}, {Table: "Hangars", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "Ship", Table: "Ships", Column: "HangarId", Path: []resource.BindingHop{{Table: "Hangars", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "Sortie", Table: "Sorties", Column: "MissionId", Path: []resource.BindingHop{{Table: "Missions", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "SortieExpense", Table: "SortieExpenses", Column: "SortieId", Path: []resource.BindingHop{{Table: "Sorties", JoinColumn: "Id", Column: "MissionId"}, {Table: "Missions", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "Squadron", Table: "Squadrons", Column: "WingId", Path: []resource.BindingHop{{Table: "Wings", JoinColumn: "Id", Column: "SectorId"}}},
		generation.JoinPathWarning{Resource: "SquadronMembership", Table: "SquadronMemberships", Column: "SquadronId", Path: []resource.BindingHop{{Table: "Squadrons", JoinColumn: "Id", Column: "WingId"}, {Table: "Wings", JoinColumn: "Id", Column: "SectorId"}}},
	})
}
