// Package readfixture provides parsed-struct fixtures for the refusal of a table or view
// field whose Go type the Spanner client cannot read: the field types the rule judges, a
// table-backed resource and a view holding refused fields, and a table-backed resource
// holding only the shapes the client reads, over the synthetic table map
// readFixtureTables in the tests.
package readfixture

import (
	"strconv"
	"time"

	"cloud.google.com/go/spanner/apiv1/spannerpb"
	"github.com/impulseframework/impulse"
)

// Level is a named type over int: the client reads it neither plain nor behind a pointer.
type Level int

// Rank is a named type over a sized integer.
type Rank int32

// Tally is a named type over int64, which the client reads by its kind.
type Tally int64

// Status is a named type over string, which the client reads by its kind, and not behind
// a pointer.
type Status string

// Flag is a named type over bool.
type Flag bool

// Bays is a named slice type over a slice of int.
type Bays []int

// Seal is a named byte slice: one value, a BYTES column.
type Seal []byte

// Point is a struct.
type Point struct {
	X int64
	Y int64
}

// Score is a named type over int that declares DecodeSpanner: the client reads it
// through the method, behind a pointer too.
type Score int

// DecodeSpanner reads the base-10 digits the client hands a decoder for an INT64.
func (s *Score) DecodeSpanner(val any) error {
	digits, ok := val.(string)
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return err
	}
	*s = Score(n)

	return nil
}

// Struct-level annotations only parse from a TypeSpec doc comment, so the structs sit in
// a grouped type block like real project sources do.
type (
	// Shapes carries one field for each type the rule's table judges. It is no resource:
	// the tests read its field types alone.
	Shapes struct {
		Count    int
		CountPtr *int
		Ranks    []int32
		Level    Level
		Status   *Status
		Bays     Bays
		LevelPtr *Level
		Flag     *Flag
		Rank     *Rank
		CodePtr  *spannerpb.TypeCode

		Total    int64
		TotalPtr *int64
		Totals   []int64
		Tally    Tally
		Kind     Status
		Label    *string
		Done     *bool
		Bytes    []byte
		Seal     Seal
		Phase    impulse.NullEnum[Status]
		Grade    impulse.NullEnum[Level]
		ID       impulse.UUID
		Ref      *impulse.UUID
		At       *time.Time
		Score    Score
		ScorePtr *Score
		Pinned   *[]int
		Point    Point
		Code     spannerpb.TypeCode
		Codes    []spannerpb.TypeCode
	}

	// Reading is a table-backed resource holding fields the client cannot read: a plain
	// int, a pointer to a named string, a named type over int, and a slice of a sized
	// integer.
	//
	// @resource
	Reading struct {
		ID     impulse.UUID `spanner:"Id"`
		Count  int          `spanner:"Count"`
		Status *Status      `spanner:"Status"`
		Level  Level        `spanner:"Level"`
		Ranks  []int32      `spanner:"Ranks"`
	}

	// Gauge is a table-backed resource holding only shapes the client reads.
	//
	// @resource
	Gauge struct {
		ID       impulse.UUID             `spanner:"Id"`
		Total    int64                    `spanner:"Total"`
		TotalPtr *int64                   `spanner:"TotalPtr"`
		Totals   []int64                  `spanner:"Totals"`
		Tally    Tally                    `spanner:"Tally"`
		Kind     Status                   `spanner:"Kind"`
		Label    *string                  `spanner:"Label"`
		Done     *bool                    `spanner:"Done"`
		Bytes    []byte                   `spanner:"Bytes"`
		Seal     Seal                     `spanner:"Seal"`
		Phase    impulse.NullEnum[Status] `spanner:"Phase"`
		Grade    impulse.NullEnum[Level]  `spanner:"Grade"`
		Ref      *impulse.UUID            `spanner:"Ref"`
		At       *time.Time               `spanner:"At"`
		Score    Score                    `spanner:"Score"`
		ScorePtr *Score                   `spanner:"ScorePtr"`
	}

	// Board is a view holding a pointer to a named string.
	//
	// @virtual
	Board struct {
		ID     impulse.UUID `spanner:"Id" index:"true"` // @primarykey
		Status *Status      `spanner:"Status"`
	}
)
