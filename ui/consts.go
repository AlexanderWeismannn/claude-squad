package ui

// FallBackText is the splash shown in the preview pane when there is no session
// output to show. One word now rather than two stacked, so JoinVertical has
// nothing left to centre against — the caller centres the block as a whole.
//
// ANSI Shadow, with the background filled by ░ rather than spaces to match the
// glyph weight of the letters.
var FallBackText = `
░█████╗░██████╗░██████╗░░█████╗░██╗████████╗
██╔══██╗██╔══██╗██╔══██╗██╔══██╗██║╚══██╔══╝
███████║██║░░██║██████╔╝██║░░██║██║░░░██║░░░
██╔══██║██║░░██║██╔══██╗██║░░██║██║░░░██║░░░
██║░░██║██████╔╝██║░░██║╚█████╔╝██║░░░██║░░░
╚═╝░░╚═╝╚═════╝░╚═╝░░╚═╝░╚════╝░╚═╝░░░╚═╝░░░
`
