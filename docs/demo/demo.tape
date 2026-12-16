# The README demo. Run docs/demo/record.sh, which sets $DEMO and builds th.
Output docs/assets/demo.gif

Set Shell bash
Set FontSize 15
Set Width 1500
Set Height 860
Set Padding 12
Set Framerate 24
Set TypingSpeed 40ms
Set Theme { "background": "#0E0F13", "foreground": "#D8DEE9", "cursor": "#D8DEE9", "selection": "#1C2130", "black": "#0E0F13", "red": "#FC8181", "green": "#68D391", "yellow": "#F6E05E", "blue": "#63B3ED", "magenta": "#B794F6", "cyan": "#4FD1C5", "white": "#D8DEE9", "brightBlack": "#8A93A6", "brightRed": "#FC8181", "brightGreen": "#68D391", "brightYellow": "#F6E05E", "brightBlue": "#90CDF4", "brightMagenta": "#B794F6", "brightCyan": "#4FD1C5", "brightWhite": "#FFFFFF" }

Hide
Type `export HOME=$DEMO/home TH_NOTIFY=off TMUX_TMPDIR=$DEMO/tmux PATH=$DEMO/bin:$PATH PS1='$ '; cd ~; clear`
Enter
Type `(TH=$DEMO/bin/th play $DEMO >/dev/null 2>&1 &); th`
Enter
Sleep 1.5s
Show

# Agents start; one stops to ask permission and jumps to the top.
Sleep 9s

# Walk the lanes: the nested sub-worktree, a working agent, the failed test.
Down
Sleep 1.2s
Down
Sleep 2s
Down
Sleep 3s

# Back to the agent waiting on you; ⏎ opens its actions.
Up
Sleep 0.6s
Up
Sleep 0.6s
Up
Sleep 1.5s
Enter
Sleep 3s

# Its terminal theme: each worktree gets its own.
Type "T"
Sleep 2.5s
Down
Sleep 0.6s
Down
Sleep 1.2s
Escape
Sleep 0.6s
Escape
Sleep 1s

# Every agent at once.
Type "2"
Sleep 3.5s
Type "1"
Sleep 2s
