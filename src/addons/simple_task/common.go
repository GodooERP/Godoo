package simpletask

import "godoo/internal/orm"

type Attrs = orm.Attrs
type Rec = orm.Rec

var Addon = orm.Addon
var Binary = orm.Binary
var Bool = orm.Bool
var Day = orm.Day
var Define = orm.Define
var LongTextBuilder = orm.LongTextBuilder
var Many = orm.Many
var Many2Many = orm.Many2Many
var Monetary = orm.Monetary
var Number = orm.Number
var Pick = orm.Pick
var Ref = orm.Ref
var Str = orm.Str
var Time = orm.Time
var Whole = orm.Whole

// init makes the simple_task module available to manifest-based addon
// discovery (orm.DiscoverModules in cmd/server) and binds its boot seed.
func init() {
	orm.RegisterModule("simple_task", Module)
	orm.RegisterSeed("simple_task", Seed)
}
