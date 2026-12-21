package assets

// Bundle definitions transcribed from odoo19_clean/odoo/addons/web/
// __manifest__.py 'assets' (web module), limited to the backend/webclient
// bundles. Entry kinds mirror Odoo's: file/glob, ("include", bundle),
// ("remove", pattern), ("after", anchor, file).

// Entry is one bundle directive.
type Entry struct {
	Kind   string // "file", "include", "remove", "after"
	Path   string // file/glob path, bundle name (include), remove pattern
	Anchor string // for "after": insert Path after this file
}

func file(p string) Entry                 { return Entry{Kind: "file", Path: p} }
func include(b string) Entry              { return Entry{Kind: "include", Path: b} }
func remove(p string) Entry               { return Entry{Kind: "remove", Path: p} }
func after(anchor, p string) Entry        { return Entry{Kind: "after", Path: p, Anchor: anchor} }
func bundleList(entries ...Entry) []Entry { return entries }

var defaultBundles = map[string][]Entry{
	"web._assets_primary_variables": bundleList(
		file("web/static/src/scss/primary_variables.scss"),
		file("web/static/src/**/*.variables.scss"),
	),
	"web._assets_secondary_variables": bundleList(
		file("web/static/src/scss/secondary_variables.scss"),
	),
	"web._assets_helpers": bundleList(
		file("web/static/lib/bootstrap/scss/_functions.scss"),
		file("web/static/lib/bootstrap/scss/_mixins.scss"),
		file("web/static/src/scss/functions.scss"),
		file("web/static/src/scss/mixins_forwardport.scss"),
		file("web/static/src/scss/bs_mixins_overrides.scss"),
		file("web/static/src/scss/utils.scss"),
		include("web._assets_primary_variables"),
		include("web._assets_secondary_variables"),
	),
	"web._assets_backend_helpers": bundleList(
		file("web/static/src/scss/bootstrap_overridden.scss"),
		file("web/static/src/scss/bs_mixins_overrides_backend.scss"),
	),
	"web._assets_bootstrap": bundleList(
		file("web/static/src/scss/import_bootstrap.scss"),
		file("web/static/src/scss/utilities_custom.scss"),
		file("web/static/lib/bootstrap/scss/utilities/_api.scss"),
		file("web/static/src/scss/bootstrap_review.scss"),
	),
	"web._assets_bootstrap_backend": bundleList(
		include("web._assets_bootstrap"),
		after("web/static/src/scss/utilities_custom.scss", "web/static/src/scss/utilities_custom_backend.scss"),
		file("web/static/src/scss/bootstrap_review_backend.scss"),
	),
	"web._assets_core": bundleList(
		file("web/static/src/module_loader.js"),
		file("web/static/lib/luxon/luxon.js"),
		file("web/static/lib/owl/owl.js"),
		file("web/static/lib/owl/odoo_module.js"),
		file("web/static/src/env.js"),
		file("web/static/src/session.js"),
		file("web/static/src/core/utils/transitions.scss"),
		file("web/static/src/core/**/*"),
		remove("web/static/src/core/emoji_picker/emoji_data.js"),
	),
	"web.assets_backend": bundleList(
		include("web._assets_helpers"),
		include("web._assets_backend_helpers"),
		file("web/static/src/scss/pre_variables.scss"),
		file("web/static/lib/bootstrap/scss/_variables.scss"),
		file("web/static/lib/bootstrap/scss/_variables-dark.scss"),
		file("web/static/lib/bootstrap/scss/_maps.scss"),
		include("web._assets_bootstrap_backend"),
		include("web._assets_core"),
		file("web/static/src/libs/fontawesome/css/font-awesome.css"),
		file("web/static/lib/odoo_ui_icons/*"),
		file("web/static/src/webclient/navbar/navbar.scss"),
		file("web/static/src/scss/animation.scss"),
		file("web/static/src/scss/fontawesome_overridden.scss"),
		file("web/static/src/scss/mimetypes.scss"),
		file("web/static/src/scss/ui.scss"),
		file("web/static/src/views/fields/translation_dialog.scss"),
		file("web/static/src/polyfills/**/*.js"),
		file("web/static/lib/popper/popper.js"),
		file("web/static/lib/bootstrap/js/dist/util/index.js"),
		file("web/static/lib/bootstrap/js/dist/dom/data.js"),
		file("web/static/lib/bootstrap/js/dist/dom/event-handler.js"),
		file("web/static/lib/bootstrap/js/dist/dom/manipulator.js"),
		file("web/static/lib/bootstrap/js/dist/dom/selector-engine.js"),
		file("web/static/lib/bootstrap/js/dist/util/config.js"),
		file("web/static/lib/bootstrap/js/dist/util/component-functions.js"),
		file("web/static/lib/bootstrap/js/dist/util/backdrop.js"),
		file("web/static/lib/bootstrap/js/dist/util/focustrap.js"),
		file("web/static/lib/bootstrap/js/dist/util/sanitizer.js"),
		file("web/static/lib/bootstrap/js/dist/util/scrollbar.js"),
		file("web/static/lib/bootstrap/js/dist/util/swipe.js"),
		file("web/static/lib/bootstrap/js/dist/util/template-factory.js"),
		file("web/static/lib/bootstrap/js/dist/base-component.js"),
		file("web/static/lib/bootstrap/js/dist/alert.js"),
		file("web/static/lib/bootstrap/js/dist/button.js"),
		file("web/static/lib/bootstrap/js/dist/carousel.js"),
		file("web/static/lib/bootstrap/js/dist/collapse.js"),
		file("web/static/lib/bootstrap/js/dist/dropdown.js"),
		file("web/static/lib/bootstrap/js/dist/modal.js"),
		file("web/static/lib/bootstrap/js/dist/offcanvas.js"),
		file("web/static/lib/bootstrap/js/dist/tooltip.js"),
		file("web/static/lib/bootstrap/js/dist/popover.js"),
		file("web/static/lib/bootstrap/js/dist/scrollspy.js"),
		file("web/static/lib/bootstrap/js/dist/tab.js"),
		file("web/static/lib/bootstrap/js/dist/toast.js"),
		file("web/static/src/libs/bootstrap.js"),
		file("web/static/lib/dompurify/DOMpurify.js"),
		file("base/static/src/css/modules.css"),
		file("web/static/src/core/utils/transitions.scss"),
		file("web/static/src/model/**/*"),
		file("web/static/src/search/**/*"),
		file("web/static/src/webclient/icons.scss"),
		file("web/static/src/views/**/*"),
		remove("web/static/src/views/graph/**"),
		remove("web/static/src/views/pivot/**"),
		file("web/static/src/webclient/**/*"),
		remove("web/static/src/webclient/clickbot/clickbot.js"),
		remove("web/static/src/views/form/button_box/*.scss"),
		remove("web/static/src/webclient/actions/reports/**/*"),
		file("web/static/src/webclient/actions/reports/*.js"),
		file("web/static/src/webclient/actions/reports/*.xml"),
		file("web/static/src/scss/ace.scss"),
		file("web/static/src/scss/base_document_layout.scss"),
		file("base/static/src/scss/res_partner.scss"),
		file("base/static/src/scss/res_users.scss"),
		file("web/static/src/views/form/button_box/*.scss"),
		remove("web/static/src/**/*.dark.scss"),
	),
	"web.assets_backend_lazy": bundleList(
		include("web._assets_helpers"),
		include("web._assets_backend_helpers"),
		file("web/static/src/scss/pre_variables.scss"),
		file("web/static/lib/bootstrap/scss/_variables.scss"),
		file("web/static/lib/bootstrap/scss/_variables-dark.scss"),
		file("web/static/lib/bootstrap/scss/_maps.scss"),
		file("web/static/src/views/graph/**"),
		file("web/static/src/views/pivot/**"),
	),
	"web.assets_web": bundleList(
		include("web.assets_backend"),
		file("web/static/src/main.js"),
		file("web/static/src/start.js"),
	),
	"web.assets_web_print": bundleList(
		file("web/static/src/scss/functions.scss"),
		file("web/static/src/scss/primary_variables_print.scss"),
		file("web/static/src/**/*.print_variables.scss"),
		include("web.assets_backend"),
	),
	"web.assets_web_dark": bundleList(
		include("web.assets_web"),
		file("web/static/src/**/*.dark.scss"),
	),
	"web.assets_emoji": bundleList(
		file("web/static/src/core/emoji_picker/emoji_data.js"),
	),
	"web.assets_backend_lazy_dark": bundleList(
		include("web.assets_backend_lazy"),
	),
	// Lazy library bundles, served on demand via /web/bundle/<name>
	// (calendar/graph/pivot views load these at runtime).
	"web.fullcalendar_lib": bundleList(
		file("web/static/lib/fullcalendar/core/index.global.js"),
		file("web/static/lib/fullcalendar/core/locales-all.global.js"),
		file("web/static/lib/fullcalendar/interaction/index.global.js"),
		file("web/static/lib/fullcalendar/daygrid/index.global.js"),
		file("web/static/lib/fullcalendar/luxon3/index.global.js"),
		file("web/static/lib/fullcalendar/timegrid/index.global.js"),
		file("web/static/lib/fullcalendar/list/index.global.js"),
	),
	"web.chartjs_lib": bundleList(
		file("web/static/lib/Chart/Chart.js"),
		file("web/static/lib/chartjs-adapter-luxon/chartjs-adapter-luxon.js"),
	),
}
