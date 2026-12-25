package ui

const (
	focusRail = iota
	focusRooms
	focusTimeline
	focusComposer
	focusCount
)

const (
	viewMain = iota
	viewLogin
)

const (
	loginPassword = iota
	loginOAuth
	loginSSO
	loginTypeCount
)

const (
	inputHomeserver = iota
	inputUser
	inputPassword
)

// Layout breakpoints from PLAN.md section 4.
const (
	minWidth         = 50
	minHeight        = 24 // The usual 80x24 terminal fits
	railBreakpoint   = 100
	railWidth        = 4   // Box width with padding, 6 columns with borders
	threadBreakpoint = 140 // From here a thread gets its own column
	avatarW          = 2   // Cells
	avatarH          = 2
	infoAvatarW      = 12
	infoAvatarH      = 6
	composerMaxRows  = 5
	groupingMinutes  = 5
)
