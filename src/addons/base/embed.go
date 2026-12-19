package base

import "embed"

// Static holds the base module's static assets (copied from
// odoo19_clean/odoo/odoo/addons/base/static), used by the asset bundler
// for bundles referencing base/static/... files.
//
//go:embed all:static
var Static embed.FS
