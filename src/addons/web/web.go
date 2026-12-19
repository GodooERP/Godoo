// Package web embeds the Odoo web client's static assets, copied from
// odoo19_clean/odoo/addons/web/static (follow the Python tree layout).
// Served at /web/static/... by the webroutes package.
package web

import "embed"

// Static holds the copied web static tree.
//
//go:embed all:static
var Static embed.FS
