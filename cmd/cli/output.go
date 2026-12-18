package cli

import (
	"encoding/json"
	"fmt"
	"os"
)

// output prints progress for people, or nothing but one JSON object when
// --json is given, so programs (such as the Windows setup app) can run the
// commands and read the result from stdout.
type output struct{ json bool }

func (o output) say(a ...any) {
	if !o.json {
		fmt.Println(a...)
	}
}

func (o output) result(v any) error {
	if !o.json {
		return nil
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false) // keep & in upload links readable
	return enc.Encode(v)
}

// fail ends the command with an error. With --json the error is printed as
// {"error": "..."} on stdout as well; the exit code is non-zero either way.
func (o output) fail(err error) error {
	if o.json {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
	}
	return err
}
