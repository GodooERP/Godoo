package orm

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// External IDs (Python ir.model.data): "module.name" uniquely identifies
// a record for import/export/sync. Data-file loading registers xmlids
// via RegisterXMLID (upsert by (module, name)); export creates missing
// ones on demand via EnsureXMLID, mirroring Python's __ensure_xml_id__
// (__export__.<table>_<id>_<rand8>). There is deliberately no noupdate
// flag: seeding always rebinds.

const XMLIDModel = "ir.model.data"

func completeXMLID(module, name string) string {
	if module == "" {
		return name
	}
	return module + "." + name
}

func (e *Env) xmlidIDsByModuleName(module, name string) []int {
	if e.Reg.Models[XMLIDModel] == nil {
		return nil
	}
	var out []int
	for _, id := range e.Store.Search(XMLIDModel, "module", module) {
		if rec, ok := e.Store.Get(XMLIDModel, id); ok {
			if n, _ := rec["name"].(string); n == name {
				out = append(out, id)
			}
		}
	}
	return out
}

// XMLIDLookup resolves "module.name" to (model, res_id). Stale rows
// whose target record no longer exists are ignored.
func (e *Env) XMLIDLookup(xmlid string) (string, int, bool) {
	i := strings.Index(xmlid, ".")
	if i < 0 || e.Reg.Models[XMLIDModel] == nil {
		return "", 0, false
	}
	module, name := xmlid[:i], xmlid[i+1:]
	for _, id := range e.xmlidIDsByModuleName(module, name) {
		rec, ok := e.Store.Get(XMLIDModel, id)
		if !ok {
			continue
		}
		model, _ := rec["model"].(string)
		resID, ok := ToInt(rec["res_id"])
		if !ok || e.Reg.Models[model] == nil {
			continue
		}
		if _, exists := e.Store.Get(model, resID); exists {
			return model, resID, true
		}
	}
	return "", 0, false
}

// RegisterXMLID upserts the (module, name) -> (model, res_id) mapping.
func (e *Env) RegisterXMLID(module, name, model string, resID int) error {
	if e.Reg.Models[XMLIDModel] == nil {
		return fmt.Errorf("model %q is not registered", XMLIDModel)
	}
	vals := Attrs{
		"module":        module,
		"name":          name,
		"model":         model,
		"res_id":        resID,
		"complete_name": completeXMLID(module, name),
	}
	if ids := e.xmlidIDsByModuleName(module, name); len(ids) > 0 {
		return e.Write(XMLIDModel, []int{ids[0]}, vals)
	}
	_, err := e.Create(XMLIDModel, vals)
	return err
}

// EnsureXMLID returns the record's existing xmlid, creating a
// __export__ one when missing (Python __ensure_xml_id__). A registered
// non-__export__ xmlid wins over a synthetic one. ok=false when the
// ir.model.data model is not in the registry.
func (e *Env) EnsureXMLID(model string, resID int) (string, bool) {
	if e.Reg.Models[XMLIDModel] == nil {
		return "", false
	}
	type candidate struct{ module, name string }
	var cands []candidate
	for _, id := range e.Store.Search(XMLIDModel, "model", model) {
		rec, ok := e.Store.Get(XMLIDModel, id)
		if !ok {
			continue
		}
		if rid, ok := ToInt(rec["res_id"]); ok && rid == resID {
			mod, _ := rec["module"].(string)
			nm, _ := rec["name"].(string)
			cands = append(cands, candidate{mod, nm})
		}
	}
	if len(cands) > 0 {
		sort.Slice(cands, func(i, j int) bool {
			ei, ej := cands[i].module == "__export__", cands[j].module == "__export__"
			if ei != ej {
				return !ei
			}
			if cands[i].module != cands[j].module {
				return cands[i].module < cands[j].module
			}
			return cands[i].name < cands[j].name
		})
		return completeXMLID(cands[0].module, cands[0].name), true
	}

	table := strings.ReplaceAll(model, ".", "_")
	for attempt := 0; attempt < 4; attempt++ {
		var rnd [4]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", false
		}
		name := fmt.Sprintf("%s_%d_%s", table, resID, hex.EncodeToString(rnd[:]))
		if len(e.xmlidIDsByModuleName("__export__", name)) > 0 {
			continue
		}
		if err := e.RegisterXMLID("__export__", name, model, resID); err != nil {
			return "", false
		}
		return completeXMLID("__export__", name), true
	}
	return "", false
}
