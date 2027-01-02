package aloud

import (
	"image"

	"gioui.org/op"

	"github.com/some-du6e/clack/internal/i18n"
)

// icon is before what an icon stands for, which names a button that has neither
// words nor a hint.
const icon = "\x1c"

// iconWords are the icons that say what their button does wherever they are.
var iconWords = map[string]string{
	"add":                      "Add",
	"arrow-left":               "Back",
	"back":                     "Back",
	"bell":                     "Notifications",
	"bell-off":                 "Notifications",
	"bookmark":                 "Save for later",
	"bookmark-filled":          "Remove from Later",
	"caret-left-full":          "Back",
	"clear":                    "Clear",
	"clock":                    "History",
	"close":                    "Close",
	"close-circle":             "Clear",
	"close-small":              "Close",
	"cog":                      "Preferences",
	"compose":                  "New message",
	"copy":                     "Copy",
	"download":                 "Download",
	"edit":                     "Edit",
	"ellipsis":                 "More actions",
	"ellipsis-vertical":        "More actions",
	"ellipsis-vertical-filled": "More actions",
	"emoji":                    "Emoji",
	"external-link":            "Open in browser",
	"filter":                   "Filter",
	"filter-sliders":           "Filter",
	"headphones":               "Huddle",
	"help":                     "Help",
	"kebab":                    "More actions",
	"mark-as-read":             "Mark as read",
	"more":                     "More actions",
	"more-horizontal":          "More actions",
	"more-vertical":            "More actions",
	"pause":                    "Pause",
	"pencil":                   "Edit",
	"play":                     "Play",
	"plus":                     "Add",
	"plus-small":               "Add",
	"preferences":              "Preferences",
	"refresh":                  "Refresh",
	"remove":                   "Remove",
	"search":                   "Search",
	"send":                     "Send",
	"settings":                 "Preferences",
	"sort":                     "Sort",
	"star":                     "Star",
	"todo-add":                 "Add to-do",
	"star-filled":              "Starred",
	"trash":                    "Delete",
	"vertical-ellipsis":        "More actions",
	"x":                        "Close",
	"x-circle":                 "Clear",
}

// Stands has a button that is only a picture read as what it shows: whose photo,
// what an emoji is called.
func Stands(ops *op.Ops, sz image.Point, what string) {
	if On() && what != "" {
		mark(ops, sz, icon+plain(what))
	}
}

// Icon tells that an icon of size sz was drawn at the current origin.
func Icon(ops *op.Ops, sz image.Point, name string) {
	if !On() {
		return
	}
	if words := iconWords[name]; words != "" {
		mark(ops, sz, icon+i18n.L(words))
	}
}
