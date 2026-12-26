# VHS demo: ccreel
# Generate: `vhs docs/demo/demo.tape` at the repo root (needs go, fzf and bat on PATH)
# Shows: conversations from all repos in one list, narrowed by typing `@app #417`, resumed with Enter
# Material: fictional sessions written by docs/demo/gensessions. docs/demo/claude is started instead of claude
# Length: about 10 seconds

Output docs/demo/demo.gif

Set FontSize 18
Set Width 1600
Set Height 700
Set Theme "Catppuccin Mocha"
Set TypingSpeed 80ms

Hide
Type "export DEMO=$(mktemp -d) PS1='$ '"
Enter
Type "go build -o $DEMO/ccreel ./cmd/ccreel && go run ./docs/demo/gensessions $DEMO/cfg"
Enter
Type "export PATH=$DEMO:$PATH CLAUDE_CONFIG_DIR=$DEMO/cfg CCREEL_CONFIG_DIRS= CCREEL_HUB= CCREEL_CLAUDE=$PWD/docs/demo/claude"
Enter
Sleep 8s
Type "clear"
Enter
Show

Set TypingSpeed 20ms
Type "# every repo's sessions in one list; narrow with @repo #issue, Enter resumes"
Enter
Sleep 800ms
Set TypingSpeed 80ms
Type "ccreel"
Enter
Sleep 2s
Type "@app"
Sleep 1.5s
Type " #417"
Sleep 2.5s
Enter
Sleep 2s
