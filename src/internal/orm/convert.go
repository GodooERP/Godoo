package orm

import "encoding/json"

// Numeric conversion helpers for field values. Stores may round-trip
// numbers (e.g. JSONB decodes every number as float64), so business code
// must not type-assert raw int/float64 — use these instead.

// ToFloat converts any numeric value to float64 (0 when non-numeric).
func ToFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}

// ToInt converts any numeric value to int.
func ToInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, n != 0
	case int64:
		return int(n), n != 0
	case float64:
		return int(n), n != 0
	case float32:
		return int(n), n != 0
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), i != 0
		}
		f, _ := n.Float64()
		return int(f), f != 0
	default:
		return 0, false
	}
}
