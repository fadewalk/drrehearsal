package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fadewalk/drrehearsal/internal/engine"
	"github.com/fadewalk/drrehearsal/internal/spec"
)

// stdin is shared by every prompt. Creating a new bufio.Reader per question
// would drop whatever the previous reader had already buffered, which is how
// multi-approval prompts end up eating each other's input.
var stdin = bufio.NewReader(os.Stdin)

// terminalApprover asks for a name, then a yes. The names supplied with
// --approver become defaults, so a team can rehearse the flow once and then
// run it with the same identities.
func terminalApprover(names []string) engine.Approver {
	return func(s spec.Step, index, total int) (engine.Approval, bool, error) {
		label := s.Name
		if s.ID != "" {
			label = s.ID + ": " + s.Name
		}
		def := ""
		if index-1 < len(names) {
			def = names[index-1]
		}

		question := fmt.Sprintf("Approval %d/%d for %s — your name", index, total, label)
		if def != "" {
			question += " [" + def + "]"
		}
		line, err := promptLine(question)
		if err != nil {
			return engine.Approval{}, false, err
		}
		name := strings.TrimSpace(line)
		if name == "" {
			name = def
		}
		if name == "" {
			name = operatorName()
		}

		ok, err := promptYes(fmt.Sprintf("%s approves %s?", name, label))
		if err != nil {
			return engine.Approval{}, false, err
		}
		return engine.Approval{By: name, At: time.Now(), Via: "terminal"}, ok, nil
	}
}

func promptLine(question string) (string, error) {
	fmt.Fprintf(os.Stderr, "\n? %s: ", question)
	line, err := stdin.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("read answer: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func promptYes(question string) (bool, error) {
	fmt.Fprintf(os.Stderr, "? %s [y/N]: ", question)
	line, err := stdin.ReadString('\n')
	if err != nil {
		return false, fmt.Errorf("read answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}
