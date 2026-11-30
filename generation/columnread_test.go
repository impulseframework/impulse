package generation

import (
	"reflect"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"cloud.google.com/go/spanner/apiv1/spannerpb"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/generation/parser"
)

// Test_spannerClientColumnReads holds the Spanner client to what columnReadRefusal says
// of it: it reads an integer column into int64 alone, refusing every other integer kind,
// a pointer to one, a slice of one, and a named type over one; behind a pointer it reads
// the plain types and refuses a named type over one; it reads impulse.NullEnum over a
// named string and over a named int, NULL included; and it reads a protocol buffer enum,
// plain and in a slice, and not behind a pointer. Each row decodes one column of a
// row built by spanner.NewRow, through the decoder a list and a read use. When a refused
// row decodes, the client has learned the type, and the rule's list changes with it.
func Test_spannerClientColumnReads(t *testing.T) {
	t.Parallel()

	type level int
	type status string
	type tally int64

	tests := []struct {
		name    string
		column  any
		dest    any
		want    any
		wantErr string
	}{
		{name: "int is refused", column: int64(7), dest: new(int), wantErr: "type *int cannot be used for decoding INT64"},
		{name: "int8 is refused", column: int64(7), dest: new(int8), wantErr: "type *int8 cannot be used for decoding INT64"},
		{name: "int16 is refused", column: int64(7), dest: new(int16), wantErr: "type *int16 cannot be used for decoding INT64"},
		{name: "int32 is refused", column: int64(7), dest: new(int32), wantErr: "type *int32 cannot be used for decoding INT64"},
		{name: "uint is refused", column: int64(7), dest: new(uint), wantErr: "type *uint cannot be used for decoding INT64"},
		{name: "uint8 is refused", column: int64(7), dest: new(uint8), wantErr: "type *uint8 cannot be used for decoding INT64"},
		{name: "uint16 is refused", column: int64(7), dest: new(uint16), wantErr: "type *uint16 cannot be used for decoding INT64"},
		{name: "uint32 is refused", column: int64(7), dest: new(uint32), wantErr: "type *uint32 cannot be used for decoding INT64"},
		{name: "uint64 is refused", column: int64(7), dest: new(uint64), wantErr: "type *uint64 cannot be used for decoding INT64"},
		{name: "uintptr is refused", column: int64(7), dest: new(uintptr), wantErr: "type *uintptr cannot be used for decoding INT64"},
		{name: "*int is refused", column: int64(7), dest: new(*int), wantErr: "type **int cannot be used for decoding INT64"},
		{name: "[]int is refused", column: []int64{7}, dest: new([]int), wantErr: "type *[]int cannot be used for decoding ARRAY[INT64]"},
		{name: "a named type over int is refused", column: int64(7), dest: new(level), wantErr: "type *generation.level cannot be used for decoding INT64"},
		{name: "a pointer to a named type over string is refused", column: "x", dest: new(*status), wantErr: "type **generation.status cannot be used for decoding STRING"},
		{name: "a pointer to a named type over int64 is refused", column: int64(7), dest: new(*tally), wantErr: "type **generation.tally cannot be used for decoding INT64"},
		{name: "a pointer to a protocol buffer enum is refused", column: int64(7), dest: new(*spannerpb.TypeCode), wantErr: "type **spannerpb.TypeCode cannot be used for decoding INT64"},
		{name: "int64 reads", column: int64(7), dest: new(int64), want: int64(7)},
		{name: "a named type over int64 reads", column: int64(7), dest: new(tally), want: tally(7)},
		{name: "[]int64 reads", column: []int64{7}, dest: new([]int64), want: []int64{7}},
		{name: "a protocol buffer enum reads", column: int64(7), dest: new(spannerpb.TypeCode), want: spannerpb.TypeCode(7)},
		{name: "a slice of protocol buffer enums reads", column: []int64{7}, dest: new([]spannerpb.TypeCode), want: []spannerpb.TypeCode{7}},
		{name: "*int64 reads a value", column: int64(7), dest: new(*int64), want: new(int64(7))},
		{name: "*int64 reads NULL as nil", column: spanner.NullInt64{}, dest: new(*int64), want: (*int64)(nil)},
		{name: "*bool reads a value", column: true, dest: new(*bool), want: new(true)},
		{name: "*bool reads NULL as nil", column: spanner.NullBool{}, dest: new(*bool), want: (*bool)(nil)},
		{name: "*float32 reads a value", column: float32(7.5), dest: new(*float32), want: new(float32(7.5))},
		{name: "*float32 reads NULL as nil", column: spanner.NullFloat32{}, dest: new(*float32), want: (*float32)(nil)},
		{name: "impulse.NullEnum over a named string reads a value", column: "x", dest: new(impulse.NullEnum[status]), want: impulse.NullEnum[status]{Value: "x", Valid: true}},
		{name: "impulse.NullEnum over a named string reads NULL as not valid", column: spanner.NullString{}, dest: new(impulse.NullEnum[status]), want: impulse.NullEnum[status]{}},
		{name: "impulse.NullEnum over a named int reads a value", column: int64(7), dest: new(impulse.NullEnum[level]), want: impulse.NullEnum[level]{Value: 7, Valid: true}},
		{name: "impulse.NullEnum over a named int reads NULL as not valid", column: spanner.NullInt64{}, dest: new(impulse.NullEnum[level]), want: impulse.NullEnum[level]{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			row, err := spanner.NewRow([]string{"Column"}, []any{tt.column})
			if err != nil {
				t.Fatalf("spanner.NewRow() error = %v", err)
			}
			err = row.Column(0, tt.dest)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("spanner.Row.Column(%T) error = %v, want containing %q", tt.dest, err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("spanner.Row.Column(%T) error = %v", tt.dest, err)
			}
			if got := reflect.ValueOf(tt.dest).Elem().Interface(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("spanner.Row.Column(%T) = %#v, want %#v", tt.dest, got, tt.want)
			}
		})
	}
}

// readFixtureTables is the synthetic schema behind the readfixture's table-backed
// structs, with the nullability the struct's field types declare.
func readFixtureTables() map[string]*tableMetadata {
	column := func(spannerType string, nullable bool) columnMeta {
		return columnMeta{SpannerType: spannerType, IsNullable: nullable}
	}
	primaryKey := []indexMeta{{Name: "PRIMARY_KEY", PrimaryKey: true, Unique: true, Key: []indexColumn{{Column: "Id"}}}}

	tables := map[string]*tableMetadata{
		"Readings": {PkCount: 1, Columns: map[string]columnMeta{
			"Id":     {IsPrimaryKey: true, SpannerType: "STRING(36)"},
			"Count":  column("INT64", false),
			"Status": column("STRING(MAX)", true),
			"Level":  column("INT64", false),
			"Ranks":  column("ARRAY<INT64>", false),
		}, Indexes: primaryKey},
		"Gauges": {PkCount: 1, Columns: map[string]columnMeta{
			"Id":       {IsPrimaryKey: true, SpannerType: "STRING(36)"},
			"Total":    column("INT64", false),
			"TotalPtr": column("INT64", true),
			"Totals":   column("ARRAY<INT64>", false),
			"Tally":    column("INT64", false),
			"Kind":     column("STRING(MAX)", false),
			"Label":    column("STRING(MAX)", true),
			"Done":     column("BOOL", true),
			"Bytes":    column("BYTES(32)", false),
			"Seal":     column("BYTES(32)", false),
			"Phase":    column("STRING(MAX)", true),
			"Grade":    column("INT64", true),
			"Ref":      column("STRING(36)", true),
			"At":       column("TIMESTAMP", true),
			"Score":    column("INT64", false),
			"ScorePtr": column("INT64", true),
		}, Indexes: primaryKey},
	}
	for _, table := range tables {
		table.deriveIndexFlags()
	}

	return tables
}

// Test_columnReadRefusal pins the refusal of a table or view field typed with a Go type
// the Spanner client cannot read: the rule over each field type of the fixture, the
// sentence compared whole, with the client's own words quoted for a table's column type
// and left out on a view; and the refusal at extraction, on the table path and the view
// path, beside a table-backed resource holding only the shapes the client reads. The
// fixture is loaded once, and each extraction case reads a struct of its own, since a
// refusal is kept on the parsed field.
func Test_columnReadRefusal(t *testing.T) {
	t.Parallel()

	structs := fixtureStructs(loadFixture(t, "readfixture"))

	t.Run("the rule", func(t *testing.T) {
		t.Parallel()

		shapes := make(map[string]*parser.Field)
		for _, field := range structs["Shapes"].Fields() {
			shapes[field.Name()] = field
		}

		tests := []struct {
			name       string
			field      string
			columnType string
			want       string
		}{
			{name: "int", field: "Count", columnType: "INT64", want: "int cannot be read by the Spanner client (type *int cannot be used for decoding INT64); the client reads an integer as int64 alone: use int64 in place of int"},
			{name: "*int", field: "CountPtr", columnType: "INT64", want: "*int cannot be read by the Spanner client (type **int cannot be used for decoding INT64); the client reads an integer as int64 alone: use int64 in place of int"},
			{name: "[]int32", field: "Ranks", columnType: "ARRAY<INT64>", want: "[]int32 cannot be read by the Spanner client (type *[]int32 cannot be used for decoding ARRAY[INT64]); the client reads an integer as int64 alone: use int64 in place of int32"},
			{name: "a named type over int", field: "Level", columnType: "INT64", want: "readfixture.Level cannot be read by the Spanner client (type *readfixture.Level cannot be used for decoding INT64); the client reads an integer as int64 alone: use int64 in place of int in the declaration of readfixture.Level"},
			{name: "a pointer to a named type over string", field: "Status", columnType: "STRING(MAX)", want: "*readfixture.Status cannot be read by the Spanner client (type **readfixture.Status cannot be used for decoding STRING); the client reads NULL through a pointer to a plain type alone, not to a named one: type the column impulse.NullEnum[readfixture.Status], which reads NULL as not valid"},
			{name: "a pointer to a named type over string, on a view", field: "Status", want: "*readfixture.Status cannot be read by the Spanner client; the client reads NULL through a pointer to a plain type alone, not to a named one: type the column impulse.NullEnum[readfixture.Status], which reads NULL as not valid"},
			{name: "a named slice type over []int", field: "Bays", columnType: "ARRAY<INT64>", want: "readfixture.Bays cannot be read by the Spanner client (type *readfixture.Bays cannot be used for decoding ARRAY[INT64]); the client reads an integer as int64 alone: use int64 in place of int in the declaration of readfixture.Bays"},
			{name: "a pointer to a named type over int", field: "LevelPtr", columnType: "INT64", want: "*readfixture.Level cannot be read by the Spanner client (type **readfixture.Level cannot be used for decoding INT64); the client reads NULL through a pointer to a plain type alone, not to a named one: type the column impulse.NullEnum[readfixture.Level], which reads NULL as not valid"},
			{name: "a pointer to a named type over bool", field: "Flag", columnType: "BOOL", want: "*readfixture.Flag cannot be read by the Spanner client (type **readfixture.Flag cannot be used for decoding BOOL); the client reads NULL through a pointer to a plain type alone, not to a named one: type the column *bool"},
			{name: "a pointer to a named type over int32", field: "Rank", columnType: "INT64", want: "*readfixture.Rank cannot be read by the Spanner client (type **readfixture.Rank cannot be used for decoding INT64); the client reads NULL through a pointer to a plain type alone, not to a named one: type the column *int64"},
			{name: "a pointer to a protocol buffer enum", field: "CodePtr", columnType: "INT64", want: "*spannerpb.TypeCode cannot be read by the Spanner client (type **spannerpb.TypeCode cannot be used for decoding INT64); the client reads NULL through a pointer to a plain type alone, not to a named one: type the column *int64"},
			{name: "int64", field: "Total", columnType: "INT64"},
			{name: "*int64", field: "TotalPtr", columnType: "INT64"},
			{name: "[]int64", field: "Totals", columnType: "ARRAY<INT64>"},
			{name: "a named type over int64", field: "Tally", columnType: "INT64"},
			{name: "a named type over string", field: "Kind", columnType: "STRING(MAX)"},
			{name: "*string", field: "Label", columnType: "STRING(MAX)"},
			{name: "*bool", field: "Done", columnType: "BOOL"},
			{name: "[]byte", field: "Bytes", columnType: "BYTES(32)"},
			{name: "a named byte slice", field: "Seal", columnType: "BYTES(32)"},
			{name: "impulse.NullEnum over a named string", field: "Phase", columnType: "STRING(MAX)"},
			{name: "impulse.NullEnum over a named int", field: "Grade", columnType: "INT64"},
			{name: "impulse.UUID", field: "ID", columnType: "STRING(36)"},
			{name: "*impulse.UUID", field: "Ref", columnType: "STRING(36)"},
			{name: "*time.Time", field: "At", columnType: "TIMESTAMP"},
			{name: "a named type over int that declares DecodeSpanner", field: "Score", columnType: "INT64"},
			{name: "a pointer to a named type over int that declares DecodeSpanner", field: "ScorePtr", columnType: "INT64"},
			{name: "a pointer to a slice, the column typing's", field: "Pinned", columnType: "ARRAY<INT64>"},
			{name: "a struct", field: "Point", columnType: "JSON"},
			{name: "a protocol buffer enum", field: "Code", columnType: "INT64"},
			{name: "a slice of protocol buffer enums", field: "Codes", columnType: "ARRAY<INT64>"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				field, ok := shapes[tt.field]
				if !ok {
					t.Fatalf("the fixture's Shapes has no field %s", tt.field)
				}
				got, refused := columnReadRefusal(field.GoType(), tt.columnType)
				if tt.want == "" {
					if refused {
						t.Fatalf("columnReadRefusal(%s) = %q, want no refusal", field.Type(), got)
					}

					return
				}
				if !refused || got != tt.want {
					t.Errorf("columnReadRefusal(%s) = %q, %v\nwant %q", field.Type(), got, refused, tt.want)
				}
			})
		}
	})

	t.Run("at extraction", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name       string
			structName string
			virtual    bool
			want       []string
		}{
			{
				name:       "a table's fields the client cannot read are refused, quoting the client",
				structName: "Reading",
				want: []string{
					"struct Reading has field errors",
					"int cannot be read by the Spanner client (type *int cannot be used for decoding INT64); the client reads an integer as int64 alone: use int64 in place of int",
					"*readfixture.Status cannot be read by the Spanner client (type **readfixture.Status cannot be used for decoding STRING); the client reads NULL through a pointer to a plain type alone, not to a named one: type the column impulse.NullEnum[readfixture.Status], which reads NULL as not valid",
					"readfixture.Level cannot be read by the Spanner client (type *readfixture.Level cannot be used for decoding INT64); the client reads an integer as int64 alone: use int64 in place of int in the declaration of readfixture.Level",
					"[]int32 cannot be read by the Spanner client (type *[]int32 cannot be used for decoding ARRAY[INT64]); the client reads an integer as int64 alone: use int64 in place of int32",
				},
			},
			{name: "a table holding only the shapes the client reads extracts", structName: "Gauge"},
			{
				name:       "a view's field the client cannot read is refused, with no quote",
				structName: "Board",
				virtual:    true,
				want: []string{
					"struct Board has field errors",
					"*readfixture.Status cannot be read by the Spanner client; the client reads NULL through a pointer to a plain type alone, not to a named one: type the column impulse.NullEnum[readfixture.Status], which reads NULL as not valid",
				},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				c := &client{tableMap: readFixtureTables()}
				var err error
				if tt.virtual {
					_, err = c.structsToVirtualResources([]*parser.Struct{structs[tt.structName]})
				} else {
					_, err = c.structsToResources([]*parser.Struct{structs[tt.structName]})
				}
				if len(tt.want) == 0 {
					if err != nil {
						t.Fatalf("extraction error = %v, want none", err)
					}

					return
				}
				if err == nil {
					t.Fatalf("extraction error = nil, want %q", tt.want)
				}
				for _, want := range tt.want {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("extraction error = %v\nwant it to hold %q", err, want)
					}
				}
			})
		}
	})
}
