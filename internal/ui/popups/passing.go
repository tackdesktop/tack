package popups

// Passing is a popup that goes with a click outside it or a look elsewhere, as a menu, a card
// or a list to choose from, and not a dialog, which stays until it is answered.

func (*Menu) Passing() bool          { return true }
func (*Popover) Passing() bool       { return true }
func (*SearchPopover) Passing() bool { return true }
func (*EmojiPicker) Passing() bool   { return true }
func (*ProfileCard) Passing() bool   { return true }
func (*maPick) Passing() bool        { return true }
func (*dtCalendar) Passing() bool    { return true }
func (*dtTimeList) Passing() bool    { return true }
func (*srFacetSelect) Passing() bool { return true }
