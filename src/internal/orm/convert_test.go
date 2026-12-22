package orm

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestToFloatConversions(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want float64
	}{
		{"float64", 2.5, 2.5},
		{"float32", float32(1.5), 1.5},
		{"int", 3, 3},
		{"int64", int64(-4), -4},
		{"json number", json.Number("6.25"), 6.25},
		{"invalid json number", json.Number("bad"), 0},
		{"string", "12.5", 0},
		{"bool", true, 0},
		{"nil", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ToFloat(tc.in); got != tc.want {
				t.Fatalf("ToFloat(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestToIntConversions(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want int
		ok   bool
	}{
		{"int", 42, 42, true},
		{"zero int", 0, 0, false},
		{"int64", int64(7), 7, true},
		{"float64 truncates", 3.9, 3, true},
		{"float32", float32(5.0), 5, true},
		{"zero float", 0.0, 0, false},
		{"fractional below one truncates", 0.5, 0, true},
		{"json integer", json.Number("11"), 11, true},
		{"json float", json.Number("2.9"), 2, true},
		{"json zero", json.Number("0"), 0, false},
		{"json invalid", json.Number("nope"), 0, false},
		{"string", "3", 0, false},
		{"bool", true, 0, false},
		{"nil", nil, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ToInt(tc.in)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("ToInt(%v) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestNormalizeIDs(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want []int
	}{
		{"nil", nil, []int{}},
		{"int slice", []int{3, 1}, []int{1, 3}},
		{"any slice sorted", []any{3, 1.0, json.Number("2")}, []int{1, 2, 3}},
		{"drops zeros and non numeric", []any{0, false, "x", 4}, []int{4}},
		{"single int", 9, []int{9}},
		{"single float", 8.0, []int{8}},
		{"single float zero", 0.0, []int{0}},
		{"string ignored", "5", []int{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeIDs(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("NormalizeIDs(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestEmptyishAndValuesEqual(t *testing.T) {
	empty := []any{nil, false, 0, 0.0, "", int64(0), float32(0)}
	for _, v := range empty {
		if !emptyish(v) {
			t.Fatalf("emptyish(%#v) = false, want true", v)
		}
	}
	nonEmpty := []any{true, 1, -1.5, "x", []int{1}}
	for _, v := range nonEmpty {
		if emptyish(v) {
			t.Fatalf("emptyish(%#v) = true, want false", v)
		}
	}

	// Missing values on both sides are equal; zero compares equal to false.
	if !valuesEqual(nil, false) || !valuesEqual(0, nil) {
		t.Fatal("empty values must compare equal")
	}
	if valuesEqual(nil, 1) || valuesEqual("", "x") {
		t.Fatal("empty and non-empty values must differ")
	}
	// Numeric values compare across int/float representations.
	if !valuesEqual(2, 2.0) || !valuesEqual(2.0, 2) || valuesEqual(2, 3) {
		t.Fatal("numeric equality must be representation independent")
	}
	// many2one values may be given as [id, display].
	if !valuesEqual(5, []any{5, "Five"}) || valuesEqual(5, []any{6, "Six"}) {
		t.Fatal("many2one [id, display] equality failed")
	}
}

func TestCompareValues(t *testing.T) {
	if compareValues(1, 2) >= 0 || compareValues(2, 1) <= 0 || compareValues(2, 2.0) != 0 {
		t.Fatal("numeric comparison failed")
	}
	if compareValues("a", "b") >= 0 || compareValues("b", "a") <= 0 || compareValues("a", "a") != 0 {
		t.Fatal("string comparison failed")
	}
}

func TestLikeMatch(t *testing.T) {
	cases := []struct {
		value, pattern string
		ci             bool
		want           bool
	}{
		{"hello", "h%o", false, true},
		{"hello", "h_llo", false, true},
		{"hello", "h_lo", false, false},
		{"hello", "HELLO", true, true},
		{"hello", "HELLO", false, false},
		{"a.b", "a.b", false, true},
		{"axb", "a.b", false, false}, // dot is literal, not regex wildcard
		{"a+b", "a+b", false, true},
		{"line1\nline2", "line1%line2", false, true}, // % crosses newlines
		{"prefix", "%fix", false, true},
	}
	for _, tc := range cases {
		if got := likeMatch(tc.value, tc.pattern, tc.ci); got != tc.want {
			t.Fatalf("likeMatch(%q, %q, ci=%v) = %v, want %v",
				tc.value, tc.pattern, tc.ci, got, tc.want)
		}
	}
}
