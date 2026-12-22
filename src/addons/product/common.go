package product

import "godoo/internal/orm"

type Rec = orm.Rec
type DefaultFn = orm.DefaultFn

// Builder aliases keep the model declarations close to Odoo's field names.
var (
	Addon           = orm.Addon
	Bool            = orm.Bool
	Define          = orm.Define
	Image           = orm.Image
	LongTextBuilder = orm.LongTextBuilder
	Many            = orm.Many
	Number          = orm.Number
	Pick            = orm.Pick
	Ref             = orm.Ref
	Str             = orm.Str
	Whole           = orm.Whole
)

// init registers the module for manifest-based addon discovery
// (orm.DiscoverModules in cmd/server).
func init() {
	orm.RegisterModule("product", Module)
}
