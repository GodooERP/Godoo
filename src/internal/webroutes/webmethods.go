package webroutes

import (
	"fmt"
	"strings"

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
