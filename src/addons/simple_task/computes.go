package simpletask

import (
	"strings"

	"godoo/internal/orm"
)

// computeCompleteName walks the parent chain by name, so it is correct
// regardless of whether parents in the same batch have been recomputed yet.
func computeCompleteName(c *orm.Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		var parts []string
		seen := map[int]bool{}
		for cur := id; cur != 0 && !seen[cur]; {
			seen[cur] = true
			name, _ := c.Env.Read("simple.category", cur, "name").(string)
			parts = append([]string{name}, parts...)
			parentID, hasParent := orm.ToInt(c.Env.Read("simple.category", cur, "parent_id"))
			if !hasParent {
				break
			}
			cur = parentID
		}
		out[id] = strings.Join(parts, " / ")
	}
	return out, nil
}

func computeTaskCount(c *orm.Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		out[id] = len(c.Env.Search("simple.task", "project_id", id))
	}
	return out, nil
}

func computeSubtotal(c *orm.Call, _ ...any) (any, error) {
	out := map[int]any{}
	for _, id := range c.IDs {
		qty := orm.ToFloat(c.Env.Read(c.Model.Name, id, "qty"))
		price := orm.ToFloat(c.Env.Read(c.Model.Name, id, "price_unit"))
		out[id] = qty * price
	}
	return out, nil
}
