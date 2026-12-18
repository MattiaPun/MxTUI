package ui

const (
	focusRooms = iota
	focusTimeline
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
	minWidth        = 50
	minHeight       = 25
	railBreakpoint  = 100
	railWidth       = 4 // Box width with padding, 6 columns with borders
	composerInner   = 2
	groupingMinutes = 5
)
