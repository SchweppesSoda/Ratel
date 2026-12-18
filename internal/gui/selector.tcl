package require Tk
wm title . "Ratel — Codex conversations"
wm geometry . 1020x650
fconfigure stdin -encoding utf-8
fconfigure stdout -encoding utf-8 -buffering line
proc decode {v} {encoding convertfrom utf-8 [binary decode base64 $v]}
proc encode {v} {binary encode base64 -maxlen 0 [encoding convertto utf-8 $v]}
proc request {words} {
    puts [join $words "\t"]
    if {[gets stdin line] < 0} {destroy .; error "The Ratel process closed."}
    set fields [split $line "\t"]
    return [list [lindex $fields 0] [decode [lindex $fields 1]]]
}
proc showText {widget value} {
    $widget configure -state normal
    $widget delete 1.0 end
    $widget insert end $value
    $widget configure -state disabled
}
proc refresh {} {
    lassign [request [list LIST]] kind data
    .items delete [.items children {}]
    if {$kind ne "ROWS"} {showText .result $data; return}
    if {$data ne ""} {
        foreach line [split $data "\n"] {
            set fields [lmap cell [split $line "\t"] {decode $cell}]
            .items insert {} end -values $fields
        }
    }
    showText .result "Conversations in the selected store: [llength [.items children {}]]"
}
proc finishPlan {confirmed} {
    if {$confirmed && $::clientsClosed} {
        lassign [request [list APPLY CLIENTS_CLOSED]] kind msg
        refresh
    } else {lassign [request [list CANCEL]] kind msg}
    destroy .review
    showText .result $msg
}
proc preview {} {
    set selected [list PREVIEW]
    foreach item [.items selection] {lappend selected [encode [lindex [.items item $item -values] 0]]}
    lassign [request $selected] kind msg
    if {$kind ne "PLAN"} {showText .result $msg; return}
    toplevel .review
    wm title .review "Review permanent deletion"
    wm transient .review .
    wm protocol .review WM_DELETE_WINDOW {finishPlan 0}
    set ::clientsClosed 0
    text .review.plan -width 90 -height 22 -wrap word
    showText .review.plan $msg
    ttk::checkbutton .review.closed -text "I have closed the affected clients" -variable ::clientsClosed -command {
        .review.apply configure -state [expr {$::clientsClosed ? "normal" : "disabled"}]
    }
    ttk::button .review.apply -text "Delete selected" -state disabled -command {finishPlan 1}
    ttk::button .review.cancel -text Cancel -command {finishPlan 0}
    pack .review.plan -fill both -expand 1
    pack .review.closed .review.apply .review.cancel -side left -padx 6 -pady 6
    grab .review
}
proc quit {} {puts QUIT; destroy .}
ttk::treeview .items -columns {id title project status store} -show headings -selectmode extended
foreach col {id title project status store} name {Conversation Title Project Status Store} {
    .items heading $col -text $name
}
ttk::scrollbar .scroll -orient vertical -command {.items yview}
.items configure -yscrollcommand {.scroll set}
text .result -height 8 -width 70 -state disabled -wrap word
ttk::frame .buttons
ttk::button .buttons.refresh -text Refresh -command refresh
ttk::button .buttons.choose -text "Review selection" -state disabled -command preview
ttk::button .buttons.close -text Close -command quit
pack .buttons.refresh .buttons.choose .buttons.close -side left -padx 4 -pady 4
grid .items -row 0 -column 0 -sticky nsew
grid .scroll -row 0 -column 1 -sticky ns
grid .result -row 1 -column 0 -columnspan 2 -sticky nsew
grid .buttons -row 2 -column 0 -columnspan 2 -sticky w
grid columnconfigure . 0 -weight 1
grid rowconfigure . 0 -weight 2
grid rowconfigure . 1 -weight 1
bind .items <<TreeviewSelect>> {.buttons.choose configure -state [expr {[llength [.items selection]] ? "normal" : "disabled"}]}
wm protocol . WM_DELETE_WINDOW quit
after idle refresh
