package generation

import (
	"fmt"
	"go/types"
)

// columnReadRefusal is the refusal a table or view field earns for a Go type the Spanner
// client cannot read into, so that a resource whose first list would fail fails
// generation instead, naming the type to write. The client reads an integer column into
// int64 alone (its decoder reads a type by kind only as a string, an int64, a bool, a
// float32 or a float64), and behind a pointer it reads the plain types and not a type
// named over one. The field's type is read through one pointer. A byte slice is one
// value. A slice's element is judged, unless the slice is behind a pointer (the column
// typing refuses that, refusePointerToSlice), declares DecodeSpanner, or holds pointers;
// an array is not judged. A named type that declares DecodeSpanner is read through the
// method, behind a pointer too. A protocol buffer enum is read through its own methods,
// plain and as a slice's element, and not behind a pointer (isProtoEnum). columnType is
// the column's declared type where the schema knows it (a table), and the refusal then
// quotes the client's own words; a view has no schema type and the quote is left out.
// ok is false for every type the client reads. A computed resource's fields and a
// method's are not judged: their rows come from a Go function or from JSON, never from
// the client's row decoder.
func columnReadRefusal(t types.Type, columnType string) (refusal string, ok bool) {
	elem := types.Unalias(t)
	p, pointer := elem.(*types.Pointer)
	if pointer {
		elem = types.Unalias(p.Elem())
	}
	if isByteSlice(elem.Underlying()) {
		return "", false
	}

	judged := elem
	// declaration is the named type whose declaration writes the integer kind: the type
	// judged when it is named, or else a named slice type over it.
	var declaration *types.Named
	if slice, isSlice := elem.Underlying().(*types.Slice); isSlice {
		if pointer {
			return "", false
		}
		if named, isNamed := elem.(*types.Named); isNamed {
			if hasMethod(named, "DecodeSpanner") {
				return "", false
			}
			declaration = named
		}
		judged = types.Unalias(slice.Elem())
		if _, holdsPointers := judged.(*types.Pointer); holdsPointers {
			return "", false
		}
	}

	named, isNamed := judged.(*types.Named)
	if isNamed {
		if hasMethod(named, "DecodeSpanner") || (!pointer && isProtoEnum(named)) {
			return "", false
		}
		declaration = named
	}
	basic, isBasic := judged.Underlying().(*types.Basic)
	if !isBasic {
		return "", false
	}

	spelled := typeStringer(t)
	msg := spelled + " cannot be read by the Spanner client"
	if columnType != "" {
		msg = fmt.Sprintf("%s (type *%s cannot be used for decoding %s)", msg, spelled, spannerDecodeSpelling(columnType))
	}
	if pointer && isNamed {
		if fix, hasFix := pointerReadFix(named, basic.Kind()); hasFix {
			return msg + "; the client reads NULL through a pointer to a plain type alone, not to a named one: type the column " + fix, true
		}
	}
	if !isUnreadInteger(basic.Kind()) {
		return "", false
	}
	msg += "; the client reads an integer as int64 alone: use int64 in place of " + basicName(basic)
	if declaration != nil {
		msg += " in the declaration of " + typeStringer(declaration)
	}

	return msg, true
}

// pointerReadFix is the type a field typed as a pointer to the named type is written
// with instead, by the basic kind the named type is declared over: impulse.NullEnum over
// the named type itself where NullEnum takes the kind, the plain pointer for a bool or a
// float32, and *int64 for every other integer kind. ok is false for a kind the client
// reads by no plain pointer.
func pointerReadFix(named *types.Named, kind types.BasicKind) (fix string, ok bool) {
	switch kind {
	case types.String, types.Int, types.Int64, types.Float64:
		return "impulse.NullEnum[" + typeStringer(named) + "], which reads NULL as not valid", true
	case types.Bool:
		return "*bool", true
	case types.Float32:
		return "*float32", true
	default:
		if isUnreadInteger(kind) {
			return "*int64", true
		}

		return "", false
	}
}

// isUnreadInteger reports whether the kind is an integer kind the Spanner client cannot
// read an INT64 into: every integer kind but int64 (byte and rune are the kinds they
// alias, uint8 and int32).
func isUnreadInteger(kind types.BasicKind) bool {
	switch kind {
	case types.Int, types.Int8, types.Int16, types.Int32, types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64, types.Uintptr:
		return true
	default:
		return false
	}
}

// isProtoEnum reports whether the named type is a protocol buffer enum, a type named
// over int32 that the Spanner client reads an INT64 column into through the type's own
// methods, and a slice of which it reads an ARRAY<INT64> column into. Every generated
// enum declares the three methods of protoreflect.Enum, and it is told by their names,
// as a type the client decodes is told by DecodeSpanner.
func isProtoEnum(named *types.Named) bool {
	for _, method := range []string{"Descriptor", "Type", "Number"} {
		if !hasMethod(named, method) {
			return false
		}
	}

	return true
}
