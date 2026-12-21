package webroutes

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"godoo/internal/orm"
)

// Odoo 19 web_* specification protocol (web/models/models.py):
// specification is {field: subspec}; many2one subspec may hold "fields"
// (nested record dict) else [id, display] tuples are returned;
// one2many/many2many subspec may hold fields/limit/offset/order.

func specMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func (s *Server) webReadRecords(env *orm.Env, model string, ids []int, spec map[string]any) ([]any, error) {
	m := env.Reg.Models[model]
	if m == nil {
		return nil, &rpcErr{"odoo.exceptions.AccessError", fmt.Sprintf("model %q does not exist", model)}
	}
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		rec := map[string]any{"id": id}
		for field, rawSpec := range spec {
			sub := specMap(rawSpec)
			if field == "id" {
				continue
			}
			if field == "display_name" {
				rec[field] = env.DisplayName(model, id)
				continue
			}
			fd := m.Fields[field]
			if fd == nil {
				return nil, &rpcErr{"builtins.ValueError", fmt.Sprintf("%s has no field %q", model, field)}
			}
			if field == "password" {
				continue
			}
			value, err := env.FieldValue(model, id, field)
			if err != nil {
				return nil, err
			}
			switch fd.Type {
			case "many2one":
				if _, hasFields := sub["fields"]; hasFields && value != false {
					comodel, _ := fd.Attrs["comodel"].(string)
					cid, _ := orm.ToInt(env.Read(model, id, field))
					nested, err := s.webReadRecords(env, comodel, []int{cid}, specMap(sub["fields"]))
					if err != nil {
						return nil, err
					}
					if nestedMap, ok := nested[0].(map[string]any); ok {
						if _, wantDisplay := specMap(sub["fields"])["display_name"]; wantDisplay {
							nestedMap["display_name"] = env.DisplayName(comodel, cid)
						}
						rec[field] = nestedMap
					} else {
						rec[field] = value
					}
				} else {
					rec[field] = value
				}
			case "one2many", "many2many":
				if len(sub) == 0 {
					rec[field] = value
					continue
				}
				comodel, _ := fd.Attrs["comodel"].(string)
				comodelIDs := orm.NormalizeIDs(value)
				if ord, ok := sub["order"].(string); ok && ord != "" {
					env.OrderIDs(comodel, comodelIDs, ord)
				}
				offset := int(orm.ToFloat(sub["offset"]))
				if offset > 0 {
					if offset >= len(comodelIDs) {
						comodelIDs = []int{}
					} else {
						comodelIDs = comodelIDs[offset:]
					}
				}
				if lim := int(orm.ToFloat(sub["limit"])); lim > 0 && lim < len(comodelIDs) {
					comodelIDs = comodelIDs[:lim]
				}
				nestedSpec := specMap(sub["fields"])
				if len(nestedSpec) == 0 && sub["fields"] == nil {
					rec[field] = intsToAnys(comodelIDs)
					continue
				}
				nested, err := s.webReadRecords(env, comodel, comodelIDs, nestedSpec)
				if err != nil {
					return nil, err
				}
				rec[field] = nested
			default:
				rec[field] = value
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

func (s *Server) rpcWebSearchRead(env *orm.Env, model string, p callKWParams) (any, error) {
	// OWL calls with args=[] and kwargs {domain, specification, ...};
	// classic call_kw uses args [domain, specification].
	domain := argDomain(firstArg(p.Args))
	if domain == nil {
		domain = argDomain(p.Kwargs["domain"])
	}
	var spec map[string]any
	if len(p.Args) > 1 {
		spec = specMap(p.Args[1])
	}
	if spec == nil {
		spec = specMap(p.Kwargs["specification"])
	}
	if spec == nil {
		spec = map[string]any{}
	}
	ids, err := env.SearchDomain(model, domain)
	if err != nil {
		return nil, err
	}
	total := len(ids)
	order, _ := p.Kwargs["order"].(string)
	env.OrderIDs(model, ids, order)
	offset := kwargInt(p.Kwargs, "offset", 0)
	limit := kwargInt(p.Kwargs, "limit", 0)
	page := ids
	if offset > 0 {
		if offset >= len(page) {
			page = []int{}
		} else {
			page = page[offset:]
		}
	}
	if limit > 0 && limit < len(page) {
		page = page[:limit]
	}
	records, err := s.webReadRecords(env, model, page, spec)
	if err != nil {
		return nil, err
	}
	length := offset + len(records)
	if limit > 0 && len(records) == limit {
		countLimit := kwargInt(p.Kwargs, "count_limit", 0)
		if countLimit > 0 {
			if countLimit > length {
				length = total
				if length > countLimit {
					length = countLimit
				}
			}
		} else {
			length = total
		}
	}
	return map[string]any{"length": length, "records": records}, nil
}

// rpcWebReadGroup serves grouped list/kanban loading
// (Python web.models.web_read_group, simplified): groups records by the
// groupby specs (selection fields expand to one group per value),
// aggregates __count and :sum/:avg/:min/:max aggregates, and unfolds
// groups with __records (leaf) or __groups (sub-levels) per auto_unfold /
// opening_info. Returns {"groups": [...], "length": totalGroups}.
func (s *Server) rpcWebReadGroup(env *orm.Env, model string, p callKWParams) (any, error) {
	domain := argDomain(p.Kwargs["domain"])
	if domain == nil && len(p.Args) > 0 {
		domain = argDomain(p.Args[0])
	}
	groupby := stringListArg(p.Kwargs["groupby"])
	if len(groupby) == 0 && len(p.Args) > 1 {
		groupby = stringListArg(p.Args[1])
	}
	if len(groupby) == 0 {
		return nil, &rpcErr{"builtins.ValueError", "web_read_group requires a groupby"}
	}
	aggregates := stringListArg(p.Kwargs["aggregates"])
	if len(aggregates) == 0 && len(p.Args) > 2 {
		aggregates = stringListArg(p.Args[2])
	}
	ids, err := env.SearchDomain(model, domain)
	if err != nil {
		return nil, err
	}
	order, _ := p.Kwargs["order"].(string)
	if order != "" {
		env.OrderIDs(model, ids, order)
	}
	unfoldSpec := specMap(p.Kwargs["unfold_read_specification"])
	if unfoldSpec == nil {
		unfoldSpec = specMap(p.Kwargs["specification"])
	}
	params := &readGroupParams{
		aggregates:   aggregates,
		unfoldSpec:   unfoldSpec,
		autoUnfold:   kwargBool(p.Kwargs, "auto_unfold", false),
		unfoldLimit:  kwargInt(p.Kwargs, "unfold_read_default_limit", 80),
		openingInfo:  openingInfoByValue(p.Kwargs["opening_info"]),
	}
	groups, length := s.buildReadGroups(env, model, ids, groupby, params)
	// Top-level limit/offset slice the group list; length is the total.
	offset := kwargInt(p.Kwargs, "offset", 0)
	limit := kwargInt(p.Kwargs, "limit", 0)
	if offset > 0 {
		if offset >= len(groups) {
			groups = []any{}
		} else {
			groups = groups[offset:]
		}
	}
	if limit > 0 && limit < len(groups) {
		groups = groups[:limit]
	}
	return map[string]any{"groups": groups, "length": length}, nil
}

type readGroupParams struct {
	aggregates  []string
	unfoldSpec  map[string]any
	autoUnfold  bool
	unfoldLimit int
	openingInfo map[string]map[string]any
}

func stringListArg(v any) []string {
	var out []string
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
	}
	return out
}

func kwargBool(kwargs map[string]any, key string, def bool) bool {
	if v, ok := kwargs[key].(bool); ok {
		return v
	}
	return def
}

// openingInfoByValue indexes opening_info entries by canonical group
// value (see groupCanonical).
func openingInfoByValue(v any) map[string]map[string]any {
	out := map[string]map[string]any{}
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if m, ok := x.(map[string]any); ok {
				out[groupCanonical(m["value"])] = m
			}
		}
	}
	return out
}

// groupCanonical renders a raw group value (record value or client
// opening_info value) as a stable map key.
func groupCanonical(v any) string {
	switch t := v.(type) {
	case nil:
		return "false"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		if t == "" {
			return "false"
		}
		return "s:" + t
	case []any: // many2one [id, display] from clients
		if len(t) == 0 {
			return "false"
		}
		return groupCanonical(t[0])
	case float64:
		if t == 0 {
			return "false"
		}
		return "n:" + fmt.Sprint(int64(t))
	case int:
		if t == 0 {
			return "false"
		}
		return "n:" + fmt.Sprint(t)
	case int64:
		if t == 0 {
			return "false"
		}
		return "n:" + fmt.Sprint(t)
	default:
		return fmt.Sprintf("%#v", v)
	}
}

// splitGroupSpec splits "field:month"-style specs into field and
// granularity ("" when the suffix is not a known granularity).
func splitGroupSpec(spec string) (field, granularity string) {
	idx := strings.LastIndex(spec, ":")
	if idx <= 0 {
		return spec, ""
	}
	switch spec[idx+1:] {
	case "day", "week", "month", "quarter", "year":
		return spec[:idx], spec[idx+1:]
	}
	return spec, ""
}

func truncateDateValue(raw string, granularity string, isDatetime bool) string {
	if len(raw) < 10 {
		return raw
	}
	datePart := raw[:10]
	t, err := time.Parse("2006-01-02", datePart)
	if err != nil {
		return raw
	}
	switch granularity {
	case "day":
		// datePart as-is
	case "week":
		// Monday of the week.
		offset := (int(t.Weekday()) + 6) % 7
		t = t.AddDate(0, 0, -offset)
	case "month":
		t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	case "quarter":
		month := ((int(t.Month())-1)/3)*3 + 1
		t = time.Date(t.Year(), time.Month(month), 1, 0, 0, 0, 0, t.Location())
	case "year":
		t = time.Date(t.Year(), 1, 1, 0, 0, 0, 0, t.Location())
	}
	out := t.Format("2006-01-02")
	if isDatetime {
		out += " 00:00:00"
	}
	return out
}

// groupRecordValue extracts (canonicalKey, formattedValue) for one
// record under a groupby spec.
func (s *Server) groupRecordValue(env *orm.Env, model string, id int, spec string) (string, any) {
	fieldName, granularity := splitGroupSpec(spec)
	fd := env.Reg.Models[model].Fields[fieldName]
	raw := env.Read(model, id, fieldName)
	if fd == nil {
		return groupCanonical(raw), raw
	}
	switch fd.Type {
	case "many2one":
		idx, ok := orm.ToInt(raw)
		if !ok || idx == 0 {
			return "false", false
		}
		comodel, _ := fd.Attrs["comodel"].(string)
		return groupCanonical(idx), []any{idx, env.DisplayName(comodel, idx)}
	case "boolean":
		b, _ := raw.(bool)
		if b {
			return "true", true
		}
		return "false", false
	case "date", "datetime":
		str, _ := raw.(string)
		if str == "" {
			return "false", false
		}
		if granularity != "" {
			str = truncateDateValue(str, granularity, fd.Type == "datetime")
		}
		return "s:" + str, str
	default:
		if raw == nil || raw == false {
			return "false", false
		}
		if str, ok := raw.(string); ok && str == "" {
			return "false", false
		}
		return groupCanonical(raw), raw
	}
}

type readGroupBucket struct {
	key       string
	formatted any
	ids       []int
}

// buildReadGroups buckets ids by the first groupby spec and recurses
// for deeper levels. Returns the group dicts plus the total group
// count at this level (before any top-level limit, applied by caller
// only at the top level via slicing after this returns — nested levels
// are unfolded fully up to their own limits in opening info).
func (s *Server) buildReadGroups(env *orm.Env, model string, ids []int, groupby []string, params *readGroupParams) ([]any, int) {
	spec := groupby[0]
	fieldName, _ := splitGroupSpec(spec)
	fd := env.Reg.Models[model].Fields[fieldName]

	buckets := map[string]*readGroupBucket{}
	var order []string
	addBucket := func(key string, formatted any) *readGroupBucket {
		if b, ok := buckets[key]; ok {
			return b
		}
		b := &readGroupBucket{key: key, formatted: formatted}
		buckets[key] = b
		order = append(order, key)
		return b
	}
	for _, id := range ids {
		key, formatted := s.groupRecordValue(env, model, id, spec)
		b := addBucket(key, formatted)
		b.ids = append(b.ids, id)
	}

	// Selection fields expand to one group per value, in selection
	// order (matching Python read_group kanban columns), even when a
	// value has no records.
	if fd != nil && fd.Type == "selection" {
		ordered := []*readGroupBucket{}
		for _, value := range selectionValues(fd) {
			if b, ok := buckets["s:"+value]; ok {
				ordered = append(ordered, b)
				delete(buckets, "s:"+value)
			} else {
				ordered = append(ordered, &readGroupBucket{key: "s:" + value, formatted: value})
			}
		}
		// Remaining buckets (false / values outside the selection).
		rest := []*readGroupBucket{}
		for _, key := range order {
			if b, ok := buckets[key]; ok {
				rest = append(rest, b)
			}
		}
		sortBuckets(rest, fd, env, model)
		bucketsList := append(ordered, rest...)
		return s.finishReadGroups(env, model, bucketsList, groupby, params, 0)
	}

	list := make([]*readGroupBucket, 0, len(order))
	for _, key := range order {
		list = append(list, buckets[key])
	}
	sortBuckets(list, fd, env, model)
	return s.finishReadGroups(env, model, list, groupby, params, 0)
}

func sortBuckets(list []*readGroupBucket, fd *orm.Field, env *orm.Env, model string) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.key == "false" {
			return false
		}
		if b.key == "false" {
			return true
		}
		if fd != nil && fd.Type == "many2one" {
			_, _ = env, model
			return fmt.Sprint(a.formatted) < fmt.Sprint(b.formatted)
		}
		return a.key < b.key
	})
}

// selectionValues returns the declared selection values of a field.
func selectionValues(fd *orm.Field) []string {
	var out []string
	switch sel := fd.Attrs["selection"].(type) {
	case []string:
		out = append(out, sel...)
	case []any:
		for _, entry := range sel {
			switch e := entry.(type) {
			case string:
				out = append(out, e)
			case []any:
				if len(e) > 0 {
					if str, ok := e[0].(string); ok {
						out = append(out, str)
					}
				}
			}
		}
	}
	return out
}

// finishReadGroups turns buckets into group dicts: formatted group
// value, aggregates, and (when unfolded) __records / __groups.
func (s *Server) finishReadGroups(env *orm.Env, model string, list []*readGroupBucket, groupby []string, params *readGroupParams, depth int) ([]any, int) {
	spec := groupby[0]
	fieldName, _ := splitGroupSpec(spec)
	groups := make([]any, 0, len(list))
	for idx, bucket := range list {
		group := map[string]any{
			fieldName:  bucket.formatted,
			"__count":  len(bucket.ids),
		}
		for _, agg := range params.aggregates {
			if agg == "__count" {
				continue
			}
			fname, kind := agg, "sum"
			if parts := strings.SplitN(agg, ":", 2); len(parts) == 2 {
				fname, kind = parts[0], parts[1]
			}
			group[fname] = aggregateValues(env, model, bucket.ids, fname, kind)
		}

		folded := !params.autoUnfold || idx >= 10
		offset, limit := 0, params.unfoldLimit
		if info, ok := params.openingInfo[bucket.key]; ok {
			if fv, isBool := info["folded"].(bool); isBool {
				folded = fv
			}
			offset = kwargInt(info, "offset", 0)
			limit = kwargInt(info, "limit", params.unfoldLimit)
		}
		if !folded {
			page := bucket.ids
			if offset > 0 {
				if offset >= len(page) {
					page = []int{}
				} else {
					page = page[offset:]
				}
			}
			if limit > 0 && limit < len(page) {
				page = page[:limit]
			}
			if len(groupby) > 1 {
				subs, _ := s.buildReadGroups(env, model, page, groupby[1:], params)
				group["__groups"] = subs
			} else {
				records, err := s.webReadRecords(env, model, page, params.unfoldSpec)
				if err == nil {
					group["__records"] = records
				}
			}
		}
		_ = depth
		groups = append(groups, group)
	}
	return groups, len(list)
}

func aggregateValues(env *orm.Env, model string, ids []int, field, kind string) any {
	var sum float64
	count := 0
	var extremum float64
	for i, id := range ids {
		v := orm.ToFloat(env.Read(model, id, field))
		sum += v
		count++
		if i == 0 || (kind == "min" && v < extremum) || (kind == "max" && v > extremum) {
			extremum = v
		}
	}
	switch kind {
	case "avg":
		if count == 0 {
			return 0.0
		}
		return sum / float64(count)
	case "min", "max":
		return extremum
	case "count":
		return count
	default: // sum
		return sum
	}
}

// rpcFormattedReadGroup serves Python's formatted_read_group: a flat
// list of group dicts keyed by groupby spec, with aggregates under
// their full "field:agg" spec and "__extra_domain" per group. Used by
// the graph view; pivot uses the grouping-sets variant below.
func (s *Server) rpcFormattedReadGroup(env *orm.Env, model string, p callKWParams) (any, error) {
	domain, groupby, aggregates, err := parseReadGroupArgs(p)
	if err != nil {
		return nil, err
	}
	ids, err := env.SearchDomain(model, domain)
	if err != nil {
		return nil, err
	}
	if order, _ := p.Kwargs["order"].(string); order != "" {
		env.OrderIDs(model, ids, order)
	}
	groups := s.formattedGroups(env, model, ids, groupby, aggregates)
	offset := kwargInt(p.Kwargs, "offset", 0)
	limit := kwargInt(p.Kwargs, "limit", 0)
	if offset > 0 {
		if offset >= len(groups) {
			groups = []any{}
		} else {
			groups = groups[offset:]
		}
	}
	if limit > 0 && limit < len(groups) {
		groups = groups[:limit]
	}
	return groups, nil
}

// rpcFormattedReadGroupingSets serves formatted_read_grouping_sets:
// one formatted group list per grouping set (pivot rows/cols/cells).
func (s *Server) rpcFormattedReadGroupingSets(env *orm.Env, model string, p callKWParams) (any, error) {
	domain := argDomain(p.Kwargs["domain"])
	if domain == nil && len(p.Args) > 0 {
		domain = argDomain(p.Args[0])
	}
	aggregates := stringListArg(p.Kwargs["aggregates"])
	if len(aggregates) == 0 && len(p.Args) > 2 {
		aggregates = stringListArg(p.Args[2])
	}
	setsRaw, _ := p.Kwargs["grouping_sets"].([]any)
	if len(setsRaw) == 0 && len(p.Args) > 1 {
		setsRaw, _ = p.Args[1].([]any)
	}
	ids, err := env.SearchDomain(model, domain)
	if err != nil {
		return nil, err
	}
	if order, _ := p.Kwargs["order"].(string); order != "" {
		env.OrderIDs(model, ids, order)
	}
	result := make([]any, 0, len(setsRaw))
	for _, rawSet := range setsRaw {
		specs := stringListArg(rawSet)
		result = append(result, s.formattedGroups(env, model, ids, specs, aggregates))
	}
	return result, nil
}

func parseReadGroupArgs(p callKWParams) (domain []any, groupby, aggregates []string, err error) {
	domain = argDomain(p.Kwargs["domain"])
	if domain == nil && len(p.Args) > 0 {
		domain = argDomain(p.Args[0])
	}
	groupby = stringListArg(p.Kwargs["groupby"])
	if len(groupby) == 0 && len(p.Args) > 1 {
		groupby = stringListArg(p.Args[1])
	}
	aggregates = stringListArg(p.Kwargs["aggregates"])
	if len(aggregates) == 0 && len(p.Args) > 2 {
		aggregates = stringListArg(p.Args[2])
	}
	if len(groupby) == 0 {
		return nil, nil, nil, &rpcErr{"builtins.ValueError", "formatted_read_group requires a groupby"}
	}
	return domain, groupby, aggregates, nil
}

type formattedBucket struct {
	keys      []string
	formatted []any
	ids       []int
}

// formattedGroups buckets ids by the given groupby specs and formats
// each bucket as {spec: value, ..., aggregates, "__count": n,
// "__extra_domain": [...]}. A single selection spec expands to one
// group per declared value, even when empty.
func (s *Server) formattedGroups(env *orm.Env, model string, ids []int, specs []string, aggregates []string) []any {
	if len(specs) == 0 {
		group := map[string]any{"__count": len(ids), "__extra_domain": []any{}}
		for _, agg := range aggregates {
			if agg == "__count" {
				continue
			}
			fname, kind := agg, "sum"
			if parts := strings.SplitN(agg, ":", 2); len(parts) == 2 {
				fname, kind = parts[0], parts[1]
			}
			group[agg] = aggregateValues(env, model, ids, fname, kind)
		}
		return []any{group}
	}

	buckets := map[string]*formattedBucket{}
	var order []string
	for _, id := range ids {
		parts := make([]string, len(specs))
		formatted := make([]any, len(specs))
		for i, spec := range specs {
			parts[i], formatted[i] = s.groupRecordValue(env, model, id, spec)
		}
		joined := strings.Join(parts, "\x00")
		b, ok := buckets[joined]
		if !ok {
			b = &formattedBucket{keys: parts, formatted: formatted}
			buckets[joined] = b
			order = append(order, joined)
		}
		b.ids = append(b.ids, id)
	}

	list := make([]*formattedBucket, 0, len(order))
	for _, key := range order {
		list = append(list, buckets[key])
	}
	// Single selection spec: expand all values in declaration order.
	if len(specs) == 1 {
		fieldName, _ := splitGroupSpec(specs[0])
		if fd := env.Reg.Models[model].Fields[fieldName]; fd != nil && fd.Type == "selection" {
			byKey := map[string]*formattedBucket{}
			for _, b := range list {
				byKey[b.keys[0]] = b
			}
			expanded := make([]*formattedBucket, 0, len(list)+1)
			for _, value := range selectionValues(fd) {
				key := "s:" + value
				if b, ok := byKey[key]; ok {
					expanded = append(expanded, b)
					delete(byKey, key)
				} else {
					expanded = append(expanded, &formattedBucket{keys: []string{key}, formatted: []any{value}})
				}
			}
			rest := make([]*formattedBucket, 0, len(byKey))
			for _, b := range byKey {
				rest = append(rest, b)
			}
			sortFormattedBuckets(rest, env, model, specs)
			list = append(expanded, rest...)
		} else {
			sortFormattedBuckets(list, env, model, specs)
		}
	} else {
		sortFormattedBuckets(list, env, model, specs)
	}

	groups := make([]any, 0, len(list))
	for _, b := range list {
		group := map[string]any{"__count": len(b.ids)}
		extraDomain := []any{}
		for i, spec := range specs {
			group[spec] = b.formatted[i]
			extraDomain = append(extraDomain, groupExtraDomain(env, model, spec, b.formatted[i])...)
		}
		group["__extra_domain"] = extraDomain
		for _, agg := range aggregates {
			if agg == "__count" {
				continue
			}
			fname, kind := agg, "sum"
			if parts := strings.SplitN(agg, ":", 2); len(parts) == 2 {
				fname, kind = parts[0], parts[1]
			}
			group[agg] = aggregateValues(env, model, b.ids, fname, kind)
		}
		groups = append(groups, group)
	}
	return groups
}

func sortFormattedBuckets(list []*formattedBucket, env *orm.Env, model string, specs []string) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		for idx, spec := range specs {
			fieldName, _ := splitGroupSpec(spec)
			fd := env.Reg.Models[model].Fields[fieldName]
			if fd == nil {
				continue
			}
			if cmp := compareGroupFormatted(fd, a.formatted[idx], b.formatted[idx]); cmp != 0 {
				return cmp < 0
			}
		}
		return false
	})
}

// compareGroupFormatted orders two formatted group values for a field:
// selection by declaration order, many2one by display name, booleans
// false<true, numbers numerically, everything else lexically. False
// (empty) values sort last.
func compareGroupFormatted(fd *orm.Field, a, b any) int {
	if a == false || a == nil {
		if b == false || b == nil {
			return 0
		}
		return 1
	}
	if b == false || b == nil {
		return -1
	}
	switch fd.Type {
	case "selection":
		values := selectionValues(fd)
		ia, ib := indexOfString(values, fmt.Sprint(a)), indexOfString(values, fmt.Sprint(b))
		if ia != ib {
			if ia < 0 {
				return 1
			}
			if ib < 0 {
				return -1
			}
			return ia - ib
		}
		return 0
	case "many2one":
		return strings.Compare(m2oDisplay(a), m2oDisplay(b))
	case "boolean":
		av, bv := a == true, b == true
		if av == bv {
			return 0
		}
		if !av {
			return -1
		}
		return 1
	case "integer", "float", "monetary":
		fa, fb := orm.ToFloat(a), orm.ToFloat(b)
		if fa < fb {
			return -1
		}
		if fa > fb {
			return 1
		}
		return 0
	default:
		return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
	}
}

func indexOfString(list []string, value string) int {
	for i, v := range list {
		if v == value {
			return i
		}
	}
	return -1
}

func m2oDisplay(v any) string {
	if pair, ok := v.([]any); ok && len(pair) > 1 {
		if s, ok := pair[1].(string); ok {
			return s
		}
	}
	return fmt.Sprint(v)
}

// groupExtraDomain builds the domain leaves selecting one group:
// many2one by id, date/datetime granularities by [from, to) range,
// everything else by equality on the formatted value.
func groupExtraDomain(env *orm.Env, model string, spec string, formatted any) []any {
	fieldName, granularity := splitGroupSpec(spec)
	fd := env.Reg.Models[model].Fields[fieldName]
	if fd == nil {
		return []any{}
	}
	switch fd.Type {
	case "many2one":
		if pair, ok := formatted.([]any); ok && len(pair) > 0 {
			return []any{[]any{fieldName, "=", pair[0]}}
		}
		return []any{[]any{fieldName, "=", false}}
	case "date", "datetime":
		if formatted == false || formatted == nil {
			return []any{[]any{fieldName, "=", false}}
		}
		str, _ := formatted.(string)
		if granularity == "" {
			return []any{[]any{fieldName, "=", str}}
		}
		to := groupRangeTo(str, granularity, fd.Type == "datetime")
		return []any{
			[]any{fieldName, ">=", str},
			[]any{fieldName, "<", to},
		}
	default:
		if formatted == nil {
			formatted = false
		}
		return []any{[]any{fieldName, "=", formatted}}
	}
}

func groupRangeTo(from string, granularity string, isDatetime bool) string {
	t, err := time.Parse("2006-01-02", from[:10])
	if err != nil {
		return from
	}
	switch granularity {
	case "day":
		t = t.AddDate(0, 0, 1)
	case "week":
		t = t.AddDate(0, 0, 7)
	case "month":
		t = t.AddDate(0, 1, 0)
	case "quarter":
		t = t.AddDate(0, 3, 0)
	case "year":
		t = t.AddDate(1, 0, 0)
	}
	out := t.Format("2006-01-02")
	if isDatetime {
		out += " 00:00:00"
	}
	return out
}

func (s *Server) rpcWebRead(env *orm.Env, model string, p callKWParams) (any, error) {
	ids, err := argIDs(firstArg(p.Args))
	if err != nil {
		return nil, err
	}
	var spec map[string]any
	if len(p.Args) > 1 {
		spec = specMap(p.Args[1])
	}
	if spec == nil {
		spec = specMap(p.Kwargs["specification"])
	}
	if spec == nil {
		spec = map[string]any{}
	}
	return s.webReadRecords(env, model, ids, spec)
}

func (s *Server) rpcWebSave(env *orm.Env, model string, p callKWParams) (any, error) {
	ids, err := argIDs(firstArg(p.Args))
	if err != nil {
		return nil, err
	}
	var vals map[string]any
	if len(p.Args) > 1 {
		vals, err = argMap(p.Args[1])
		if err != nil {
			return nil, err
		}
	}
	var spec map[string]any
	if len(p.Args) > 2 {
		spec = specMap(p.Args[2])
	}
	if spec == nil {
		spec = specMap(p.Kwargs["specification"])
	}
	if spec == nil {
		spec = map[string]any{}
	}
	if len(ids) == 0 {
		id, err := s.createRecord(env, model, vals)
		if err != nil {
			return nil, err
		}
		ids = []int{id}
	} else {
		for _, id := range ids {
			if err := s.writeRecord(env, model, id, vals); err != nil {
				return nil, err
			}
		}
	}
	// next_id (OWL temp-id resolution): read that record instead.
	nextID := kwargInt(p.Kwargs, "next_id", 0)
	if len(p.Args) > 3 {
		nextID = int(orm.ToFloat(p.Args[3]))
	}
	if nextID != 0 {
		ids = []int{nextID}
	}
	if err := env.Flush(); err != nil {
		return nil, err
	}
	return s.webReadRecords(env, model, ids, spec)
}

func (s *Server) rpcWebSaveMulti(env *orm.Env, model string, p callKWParams) (any, error) {
	ids, err := argIDs(firstArg(p.Args))
	if err != nil {
		return nil, err
	}
	var valsList []any
	if len(p.Args) > 1 {
		valsList, _ = p.Args[1].([]any)
	}
	if len(ids) != len(valsList) {
		return nil, &rpcErr{"builtins.ValueError", "Each record must have a corresponding vals entry."}
	}
	var spec map[string]any
	if len(p.Args) > 2 {
		spec = specMap(p.Args[2])
	}
	if spec == nil {
		spec = specMap(p.Kwargs["specification"])
	}
	if spec == nil {
		spec = map[string]any{}
	}
	for i, id := range ids {
		vals, err := argMap(valsList[i])
		if err != nil {
			return nil, err
		}
		if err := s.writeRecord(env, model, id, vals); err != nil {
			return nil, err
		}
	}
	if err := env.Flush(); err != nil {
		return nil, err
	}
	return s.webReadRecords(env, model, ids, spec)
}

func (s *Server) rpcWebNameSearch(env *orm.Env, model string, p callKWParams) (any, error) {
	name := ""
	if len(p.Args) > 0 {
		name, _ = p.Args[0].(string)
	}
	var spec map[string]any
	if len(p.Args) > 1 {
		spec = specMap(p.Args[1])
	}
	if spec == nil {
		spec = map[string]any{}
	}
	domain := argDomain(p.Kwargs["domain"])
	ids, err := env.SearchDomain(model, domain)
	if err != nil {
		return nil, err
	}
	limit := kwargInt(p.Kwargs, "limit", 100)
	var matched []int
	lowerName := strings.ToLower(name)
	for _, id := range ids {
		if name == "" || strings.Contains(strings.ToLower(env.DisplayName(model, id)), lowerName) {
			matched = append(matched, id)
			if limit > 0 && len(matched) >= limit {
				break
			}
		}
	}
	if len(spec) == 1 {
		if _, ok := spec["display_name"]; ok {
			out := make([]any, 0, len(matched))
			for _, id := range matched {
				dn := env.DisplayName(model, id)
				out = append(out, map[string]any{
					"id": id, "display_name": dn, "__formatted_display_name": dn,
				})
			}
			return out, nil
		}
	}
	return s.webReadRecords(env, model, matched, spec)
}

func (s *Server) rpcNameCreate(env *orm.Env, model string, p callKWParams) (any, error) {
	m := env.Reg.Models[model]
	name := ""
	if len(p.Args) > 0 {
		name, _ = p.Args[0].(string)
	}
	vals := map[string]any{}
	if _, hasName := m.Fields["name"]; hasName {
		vals["name"] = name
	}
	id, err := s.createRecord(env, model, vals)
	if err != nil {
		return nil, err
	}
	if err := env.Flush(); err != nil {
		return nil, err
	}
	return []any{id, env.DisplayName(model, id)}, nil
}
