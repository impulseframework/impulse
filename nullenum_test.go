package impulse

import (
	"reflect"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/google/go-cmp/cmp"
)

// TestDecodeSpanner validates DecodeSpanner method.
func TestNullEnum_DecodeSpanner_string(t *testing.T) {
	t.Parallel()

	type namedType string

	tests := []struct {
		name    string
		input   any
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:    "Nil value",
			input:   nil,
			want:    NullEnum[namedType]{Value: "", Valid: false},
			wantErr: false,
		},
		{
			name:    "Nil *string value",
			input:   (*string)(nil),
			want:    NullEnum[namedType]{Value: "", Valid: false},
			wantErr: false,
		},
		{
			name:    "Valid string",
			input:   "testValue",
			want:    NullEnum[namedType]{Value: "testValue", Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid *string value",
			input:   new("testValue"),
			want:    NullEnum[namedType]{Value: "testValue", Valid: true},
			wantErr: false,
		},
		{
			name:    "Invalid type",
			input:   123,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.DecodeSpanner(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeSpanner() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(n, tt.want) {
				t.Errorf("DecodeSpanner() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestDecodeSpanner validates DecodeSpanner method.
func TestNullEnum_DecodeSpanner_int(t *testing.T) {
	t.Parallel()

	type namedType int

	tests := []struct {
		name    string
		input   any
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:    "Nil value",
			input:   nil,
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Nil *int value",
			input:   (*int)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Nil *int64 value",
			input:   (*int64)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Valid int",
			input:   44,
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid *int value",
			input:   new(44),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid int64",
			input:   int64(44),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid *int64",
			input:   new(int64(44)),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "digits in a string, as the client hands an INT64",
			input:   "44",
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "a negative number in a string",
			input:   "-7",
			want:    NullEnum[namedType]{Value: -7, Valid: true},
			wantErr: false,
		},
		{
			name:    "a nil *string, as the client hands a NULL INT64",
			input:   (*string)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "a *string to digits",
			input:   new("44"),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "a string that is no number",
			input:   "abc",
			wantErr: true,
		},
		{
			name:    "an empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:    "a string with a fraction",
			input:   "4.5",
			wantErr: true,
		},
		{
			name:    "a string past int64",
			input:   "9223372036854775808",
			wantErr: true,
		},
		{
			name:    "a type it does not take",
			input:   true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.DecodeSpanner(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeSpanner() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(n, tt.want) {
				t.Errorf("DecodeSpanner() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestDecodeSpanner validates DecodeSpanner method.
func TestNullEnum_DecodeSpanner_int64(t *testing.T) {
	t.Parallel()

	type namedType int64

	tests := []struct {
		name    string
		input   any
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:    "Nil value",
			input:   nil,
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Nil *int64 value",
			input:   (*int64)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Nil *int value",
			input:   (*int)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Valid int64",
			input:   int64(44),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid *int64 value",
			input:   new(int64(44)),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid int",
			input:   44,
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid *int value",
			input:   new(44),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "digits in a string, as the client hands an INT64",
			input:   "44",
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "a negative number in a string",
			input:   "-7",
			want:    NullEnum[namedType]{Value: -7, Valid: true},
			wantErr: false,
		},
		{
			name:    "a nil *string, as the client hands a NULL INT64",
			input:   (*string)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "a *string to digits",
			input:   new("44"),
			want:    NullEnum[namedType]{Value: 44, Valid: true},
			wantErr: false,
		},
		{
			name:    "a string that is no number",
			input:   "abc",
			wantErr: true,
		},
		{
			name:    "an empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:    "a string with a fraction",
			input:   "4.5",
			wantErr: true,
		},
		{
			name:    "a string past int64",
			input:   "9223372036854775808",
			wantErr: true,
		},
		{
			name:    "a type it does not take",
			input:   true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.DecodeSpanner(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeSpanner() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(n, tt.want) {
				t.Errorf("DecodeSpanner() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestDecodeSpanner validates DecodeSpanner method.
func TestNullEnum_DecodeSpanner_float64(t *testing.T) {
	t.Parallel()

	type namedType float64

	tests := []struct {
		name    string
		input   any
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:    "Nil value",
			input:   nil,
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Nil *float64 value",
			input:   (*float64)(nil),
			want:    NullEnum[namedType]{Value: 0, Valid: false},
			wantErr: false,
		},
		{
			name:    "Valid float64",
			input:   float64(44.2),
			want:    NullEnum[namedType]{Value: 44.2, Valid: true},
			wantErr: false,
		},
		{
			name:    "Valid *float64 value",
			input:   new(44.2),
			want:    NullEnum[namedType]{Value: 44.2, Valid: true},
			wantErr: false,
		},
		{
			name:    "Invalid type",
			input:   "123",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.DecodeSpanner(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeSpanner() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && !reflect.DeepEqual(n, tt.want) {
				t.Errorf("DecodeSpanner() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestNullEnum_DecodeSpanner_spannerClient reads a NullEnum column through the
// Spanner client's own row decoder, the one a list and a read of a resource use,
// for a named type over each kind a NullEnum takes: a value written by
// EncodeSpanner reads back valid, and the client's NULL of the column's type
// reads back not valid.
func TestNullEnum_DecodeSpanner_spannerClient(t *testing.T) {
	t.Parallel()

	type namedString string
	type namedInt int
	type namedInt64 int64
	type namedFloat64 float64
	type stringRecord struct{ Level NullEnum[namedString] }
	type intRecord struct{ Level NullEnum[namedInt] }
	type int64Record struct{ Level NullEnum[namedInt64] }
	type float64Record struct{ Level NullEnum[namedFloat64] }

	tests := []struct {
		name   string
		column any
		dest   any
		want   any
	}{
		{
			name:   "a named string holding a value",
			column: NullEnum[namedString]{Value: "active", Valid: true},
			dest:   &stringRecord{},
			want:   &stringRecord{Level: NullEnum[namedString]{Value: "active", Valid: true}},
		},
		{
			name:   "a named string, NULL",
			column: spanner.NullString{},
			dest:   &stringRecord{},
			want:   &stringRecord{},
		},
		{
			name:   "a named int holding a value",
			column: NullEnum[namedInt]{Value: 44, Valid: true},
			dest:   &intRecord{},
			want:   &intRecord{Level: NullEnum[namedInt]{Value: 44, Valid: true}},
		},
		{
			name:   "a named int, NULL",
			column: spanner.NullInt64{},
			dest:   &intRecord{},
			want:   &intRecord{},
		},
		{
			name:   "a named int64 holding a value",
			column: NullEnum[namedInt64]{Value: 44, Valid: true},
			dest:   &int64Record{},
			want:   &int64Record{Level: NullEnum[namedInt64]{Value: 44, Valid: true}},
		},
		{
			name:   "a named int64, NULL",
			column: spanner.NullInt64{},
			dest:   &int64Record{},
			want:   &int64Record{},
		},
		{
			name:   "a named float64 holding a value",
			column: NullEnum[namedFloat64]{Value: 44.2, Valid: true},
			dest:   &float64Record{},
			want:   &float64Record{Level: NullEnum[namedFloat64]{Value: 44.2, Valid: true}},
		},
		{
			name:   "a named float64, NULL",
			column: spanner.NullFloat64{},
			dest:   &float64Record{},
			want:   &float64Record{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			row, err := spanner.NewRow([]string{"Level"}, []any{tt.column})
			if err != nil {
				t.Fatalf("spanner.NewRow() error = %v", err)
			}
			if err := row.ToStruct(tt.dest); err != nil {
				t.Fatalf("spanner.Row.ToStruct() error = %v", err)
			}
			if !reflect.DeepEqual(tt.dest, tt.want) {
				t.Errorf("spanner.Row.ToStruct() = %+v, want %+v", tt.dest, tt.want)
			}
		})
	}
}

// TestEncodeSpanner validates EncodeSpanner.
func TestNullEnum_EncodeSpanner_string(t *testing.T) {
	t.Parallel()

	type namedType string

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  any
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: "enumValue", Valid: true},
			want:  "enumValue",
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.EncodeSpanner()
			if err != nil {
				t.Errorf("EncodeSpanner() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("EncodeSpanner() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestEncodeSpanner validates EncodeSpanner.
func TestNullEnum_EncodeSpanner_int(t *testing.T) {
	t.Parallel()

	type namedType int

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  any
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42, Valid: true},
			want:  42,
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.EncodeSpanner()
			if err != nil {
				t.Errorf("EncodeSpanner() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("EncodeSpanner() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestEncodeSpanner validates EncodeSpanner.
func TestNullEnum_EncodeSpanner_int64(t *testing.T) {
	t.Parallel()

	type namedType int64

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  any
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42, Valid: true},
			want:  int64(42),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.EncodeSpanner()
			if err != nil {
				t.Errorf("EncodeSpanner() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("EncodeSpanner() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestEncodeSpanner validates EncodeSpanner.
func TestNullEnum_EncodeSpanner_float64(t *testing.T) {
	t.Parallel()

	type namedType float64

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  any
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42.1, Valid: true},
			want:  float64(42.1),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.EncodeSpanner()
			if err != nil {
				t.Errorf("EncodeSpanner() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("EncodeSpanner() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalText validates MarshalText.
func TestNullEnum_MarshalText_string(t *testing.T) {
	t.Parallel()

	type namedType string

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: "enumValue", Valid: true},
			want:  []byte("enumValue"),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalText()
			if err != nil {
				t.Errorf("MarshalText() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalText() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalText validates MarshalText.
func TestNullEnum_MarshalText_int(t *testing.T) {
	t.Parallel()

	type namedType int

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42, Valid: true},
			want:  []byte("42"),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalText()
			if err != nil {
				t.Errorf("MarshalText() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalText() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalText validates MarshalText.
func TestNullEnum_MarshalText_int64(t *testing.T) {
	t.Parallel()

	type namedType int64

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42, Valid: true},
			want:  []byte("42"),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalText()
			if err != nil {
				t.Errorf("MarshalText() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalText() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalText validates MarshalText.
func TestNullEnum_MarshalText_float64(t *testing.T) {
	t.Parallel()

	type namedType float64

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42.1, Valid: true},
			want:  []byte("42.1"),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalText()
			if err != nil {
				t.Errorf("MarshalText() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalText() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestUnmarshalText validates UnmarshalText.
func TestNullEnum_UnmarshalText_string(t *testing.T) {
	t.Parallel()

	type namedType string

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid text",
			input: []byte("enumValue"),
			want:  NullEnum[namedType]{Value: "enumValue", Valid: true},
		},
		{
			name: "Nil text",
			// []byte(nil) produces a nil slice
			input: nil,
			want:  NullEnum[namedType]{Value: "", Valid: false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalText(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalText() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(n, tt.want) {
				t.Errorf("UnmarshalText() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestUnmarshalText validates UnmarshalText.
func TestNullEnum_UnmarshalText_int(t *testing.T) {
	t.Parallel()

	type namedType int

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid text",
			input: []byte("42"),
			want:  NullEnum[namedType]{Value: 42, Valid: true},
		},
		{
			name: "Nil text",
			// []byte(nil) produces a nil slice
			input: nil,
			want:  NullEnum[namedType]{Value: 0, Valid: false},
		},
		{
			name:    "Invalid text",
			input:   []byte("abc"),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalText(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalText() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(n, tt.want) {
				t.Errorf("UnmarshalText() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestUnmarshalText validates UnmarshalText.
func TestNullEnum_UnmarshalText_int64(t *testing.T) {
	t.Parallel()

	type namedType int64

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid text",
			input: []byte("42"),
			want:  NullEnum[namedType]{Value: 42, Valid: true},
		},
		{
			name: "Nil text",
			// []byte(nil) produces a nil slice
			input: nil,
			want:  NullEnum[namedType]{Value: 0, Valid: false},
		},
		{
			name:    "Invalid text",
			input:   []byte("abc"),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalText(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalText() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(n, tt.want) {
				t.Errorf("UnmarshalText() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestUnmarshalText validates UnmarshalText.
func TestNullEnum_UnmarshalText_float64(t *testing.T) {
	t.Parallel()

	type namedType float64

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid text",
			input: []byte("42.1"),
			want:  NullEnum[namedType]{Value: 42.1, Valid: true},
		},
		{
			name: "Nil text",
			// []byte(nil) produces a nil slice
			input: nil,
			want:  NullEnum[namedType]{Value: 0, Valid: false},
		},
		{
			name:    "Invalid text",
			input:   []byte("abc"),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalText(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalText() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(n, tt.want) {
				t.Errorf("UnmarshalText() = %+v, want %+v", n, tt.want)
			}
		})
	}
}

// TestMarshalJSON validates MarshalJSON.
func TestNullEnum_MarshalJSON_string(t *testing.T) {
	t.Parallel()

	type namedType string

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: "enumValue", Valid: true},
			want:  []byte(`"enumValue"`),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  []byte("null"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalJSON()
			if err != nil {
				t.Errorf("MarshalJSON() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalJSON() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalJSON validates MarshalJSON.
func TestNullEnum_MarshalJSON_int(t *testing.T) {
	t.Parallel()

	type namedType int

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42, Valid: true},
			want:  []byte(`42`),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  []byte("null"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalJSON()
			if err != nil {
				t.Errorf("MarshalJSON() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalJSON() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalJSON validates MarshalJSON.
func TestNullEnum_MarshalJSON_int64(t *testing.T) {
	t.Parallel()

	type namedType int64

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42, Valid: true},
			want:  []byte(`42`),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  []byte("null"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalJSON()
			if err != nil {
				t.Errorf("MarshalJSON() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalJSON() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMarshalJSON validates MarshalJSON.
func TestNullEnum_MarshalJSON_float64(t *testing.T) {
	t.Parallel()

	type namedType float64

	tests := []struct {
		name  string
		input NullEnum[namedType]
		want  []byte
	}{
		{
			name:  "Valid Enum",
			input: NullEnum[namedType]{Value: 42.1, Valid: true},
			want:  []byte(`42.1`),
		},
		{
			name:  "Invalid Enum",
			input: NullEnum[namedType]{Valid: false},
			want:  []byte("null"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.MarshalJSON()
			if err != nil {
				t.Errorf("MarshalJSON() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("MarshalJSON() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestUnmarshalJSON validates UnmarshalJSON.
func TestNullEnum_UnmarshalJSON_string(t *testing.T) {
	t.Parallel()

	type namedType string

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid Enum",
			input: []byte(`"enumValue"`),
			want:  NullEnum[namedType]{Value: "enumValue", Valid: true},
		},
		{
			name:  "Null JSON",
			input: []byte("null"),
			want:  NullEnum[namedType]{Value: "", Valid: false},
		},
		{
			name:    "Invalid JSON",
			input:   []byte(`"enumValue`), // missing closing quote
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalJSON(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if diff := cmp.Diff(tt.want, n); diff != "" {
					t.Errorf("UnmarshalJSON() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// TestUnmarshalJSON validates UnmarshalJSON.
func TestNullEnum_UnmarshalJSON_int(t *testing.T) {
	t.Parallel()

	type namedType int

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid Enum",
			input: []byte(`42`),
			want:  NullEnum[namedType]{Value: 42, Valid: true},
		},
		{
			name:  "Null JSON",
			input: []byte("null"),
			want:  NullEnum[namedType]{Value: 0, Valid: false},
		},
		{
			name:    "Invalid int Enum",
			input:   []byte(`"enumValue"`),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalJSON(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if diff := cmp.Diff(tt.want, n); diff != "" {
					t.Errorf("UnmarshalJSON() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// TestUnmarshalJSON validates UnmarshalJSON.
func TestNullEnum_UnmarshalJSON_int64(t *testing.T) {
	t.Parallel()

	type namedType int64

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid Enum",
			input: []byte(`42`),
			want:  NullEnum[namedType]{Value: 42, Valid: true},
		},
		{
			name:  "Null JSON",
			input: []byte("null"),
			want:  NullEnum[namedType]{Value: 0, Valid: false},
		},
		{
			name:    "Invalid int64 Enum",
			input:   []byte(`"enumValue"`),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalJSON(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if diff := cmp.Diff(tt.want, n); diff != "" {
					t.Errorf("UnmarshalJSON() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// TestUnmarshalJSON validates UnmarshalJSON.
func TestNullEnum_UnmarshalJSON_float64(t *testing.T) {
	t.Parallel()

	type namedType float64

	tests := []struct {
		name    string
		input   []byte
		want    NullEnum[namedType]
		wantErr bool
	}{
		{
			name:  "Valid Enum",
			input: []byte(`42.1`),
			want:  NullEnum[namedType]{Value: 42.1, Valid: true},
		},
		{
			name:  "Null JSON",
			input: []byte("null"),
			want:  NullEnum[namedType]{Value: 0, Valid: false},
		},
		{
			name:    "Invalid float64 Enum",
			input:   []byte(`"enumValue"`),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var n NullEnum[namedType]
			err := n.UnmarshalJSON(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if diff := cmp.Diff(tt.want, n); diff != "" {
					t.Errorf("UnmarshalJSON() mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}
