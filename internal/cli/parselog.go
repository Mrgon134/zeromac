package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/Mrgon134/zeromac/internal/logparse"
)

func (a *app) cmdParseLog(args []string) error {
	if len(args) > 1 {
		return usagef("usage: zeromac parse-log [file|-]")
	}
	var (
		data []byte
		err  error
		src  = "stdin"
	)
	if len(args) == 1 && args[0] != "-" {
		src = args[0]
		data, err = os.ReadFile(args[0])
	} else {
		data, err = io.ReadAll(a.stdin)
	}
	if err != nil {
		return err
	}
	res := logparse.Parse(string(data))
	if a.g.JSON {
		a.emit(map[string]any{
			"ok": true, "command": "parse-log", "source": src,
			"diagnostics": res.Diagnostics, "errors": res.Errors, "warnings": res.Warnings, "notes": res.Notes,
		})
		return nil
	}
	for _, d := range res.Diagnostics {
		fmt.Fprintln(a.stdout, d.String())
	}
	fmt.Fprintf(a.stderr, "%d error(s), %d warning(s), %d note(s)\n", res.Errors, res.Warnings, res.Notes)
	return nil
}
