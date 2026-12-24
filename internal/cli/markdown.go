package cli

import (
	"fmt"
	"html"
	"io"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// markdownLimit keeps a Markdown plan under GitHub's 65,536-character cap
// on comments, with room for whatever a workflow wraps around it.
const markdownLimit = 60000

// renderPlanMarkdown writes plan as GitHub-flavoured Markdown for a pull
// request comment. Sensitive values are masked. A plan too long for a
// comment is shortened: first to one line per change, then to the first
// changes and a count of the rest.
func renderPlanMarkdown(plan *ir.Plan, w io.Writer) error {
	plan = maskedPlan(plan)
	text := markdownText(plan, true, -1)
	if len(text) > markdownLimit {
		text = markdownText(plan, false, -1)
	}
	for keep := len(plan.Changes); len(text) > markdownLimit && keep > 0; keep /= 2 {
		text = markdownText(plan, false, keep)
	}
	_, err := io.WriteString(w, text)
	return err
}

// markdownText renders plan; details includes each change's attribute
// diff, and keep (when not negative) lists only that many changes.
func markdownText(plan *ir.Plan, details bool, keep int) string {
	var b strings.Builder
	s := plan.Summary
	if s == nil {
		s = &ir.PlanSummary{}
	}
	switch {
	case plan.RefreshOnly && plan.HasChanges():
		fmt.Fprintf(&b, "### Picklr plan: %d change(s) made outside Picklr to record in state\n\n", len(plan.Drifted))
	case plan.RefreshOnly:
		b.WriteString("### Picklr plan: no changes\n\nState matches the infrastructure.\n")
		return b.String()
	case !plan.HasChanges():
		b.WriteString("### Picklr plan: no changes\n\nInfrastructure is up-to-date.\n")
		return b.String()
	default:
		fmt.Fprintf(&b, "### Picklr plan: %d to add, %d to change, %d to replace, %d to destroy\n\n",
			s.Create, s.Update, s.Replace, s.Delete)
	}

	if !plan.RefreshOnly {
		b.WriteString("| Create | Update | Replace | Delete | Read |\n|---:|---:|---:|---:|---:|\n")
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %d |\n\n", s.Create, s.Update, s.Replace, s.Delete, s.Read)
	}
	for _, addr := range plan.Drifted {
		fmt.Fprintf(&b, "- `%s` changed outside Picklr\n", mdCode(addr))
	}
	for _, m := range plan.Moves {
		fmt.Fprintf(&b, "- `%s` has moved to `%s`\n", mdCode(m.From), mdCode(m.To))
	}
	for _, addr := range plan.Forget {
		fmt.Fprintf(&b, "- `%s` will be removed from state (it is not destroyed)\n", mdCode(addr))
	}
	for _, imp := range plan.Imports {
		fmt.Fprintf(&b, "- `%s` will be imported (id `%s`)\n", mdCode(imp.Address()), mdCode(imp.ID))
	}
	for _, p := range plan.Protect {
		if p.PreventDestroy {
			fmt.Fprintf(&b, "- `%s` will be protected from destroy\n", mdCode(p.Address))
		} else {
			fmt.Fprintf(&b, "- `%s` will no longer be protected from destroy\n", mdCode(p.Address))
		}
	}
	if len(plan.Drifted)+len(plan.Moves)+len(plan.Forget)+len(plan.Imports)+len(plan.Protect) > 0 {
		b.WriteString("\n")
	}

	var changes []*ir.ResourceChange
	for _, c := range plan.Changes {
		if c.Action != "NOOP" {
			changes = append(changes, c)
		}
	}
	shown := changes
	if keep >= 0 && keep < len(changes) {
		shown = changes[:keep]
	}
	for _, c := range shown {
		symbol := map[string]string{"CREATE": "+", "DELETE": "-", "UPDATE": "~", "REPLACE": "-/+", "READ": "<="}[c.Action]
		because := ""
		if len(c.TriggeredBy) > 0 {
			because = ", because " + html.EscapeString(strings.Join(c.TriggeredBy, ", ")) + " changes"
		} else if from, to, ok := providerChange(c); ok {
			because = ", because its provider configuration changes (" + html.EscapeString(from) + " -> " + html.EscapeString(to) + ")"
		}
		head := fmt.Sprintf("<code>%s %s</code> will be %s%s", symbol, html.EscapeString(c.Address), actionVerb(c.Action), because)
		lines := changeDiffLines(c)
		if !details || len(lines) == 0 {
			fmt.Fprintf(&b, "- %s\n", head)
			continue
		}
		fmt.Fprintf(&b, "<details><summary>%s</summary>\n\n", head)
		var body strings.Builder
		for _, l := range lines {
			op := l.op
			if op == "~" {
				op = "!" // GitHub's diff highlighting marks "!" lines as changed
			}
			fmt.Fprintf(&body, "%s %s = %s\n", op, l.key, l.value)
		}
		writeFenced(&b, "diff", body.String())
		b.WriteString("</details>\n\n")
	}
	if !details && len(shown) > 0 {
		b.WriteString("\n")
	}
	if len(shown) < len(changes) {
		fmt.Fprintf(&b, "…and %d more change(s): the plan is too long for a comment. Run `picklr plan` to see all of it.\n\n", len(changes)-len(shown))
	} else if !details && len(changes) > 0 {
		b.WriteString("_Attribute changes are left out: the plan is too long for a comment. Run `picklr plan` to see them._\n\n")
	}

	if len(plan.OutputChanges) > 0 {
		b.WriteString("#### Outputs\n\n")
		var body strings.Builder
		for _, oc := range plan.OutputChanges {
			switch oc.Action {
			case "create":
				fmt.Fprintf(&body, "+ %s = %s\n", oc.Name, formatValue(oc.After))
			case "update":
				fmt.Fprintf(&body, "! %s = %s -> %s\n", oc.Name, formatValue(oc.Before), formatValue(oc.After))
			case "delete":
				fmt.Fprintf(&body, "- %s = %s\n", oc.Name, formatValue(oc.Before))
			}
		}
		writeFenced(&b, "diff", body.String())
	}
	if len(plan.CheckResults) > 0 {
		passed, failed, unknown := countChecks(plan.CheckResults)
		fmt.Fprintf(&b, "#### Checks\n\n%d passed, %d failed, %d not known yet.\n\n", passed, failed, unknown)
		for _, r := range plan.CheckResults {
			switch r.Status {
			case "fail":
				fmt.Fprintf(&b, "- :warning: `%s` failed: %s\n", r.Name, r.Message)
			case "unknown":
				fmt.Fprintf(&b, "- `%s`: %s\n", r.Name, r.Message)
			}
		}
		if failed+unknown > 0 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// writeFenced writes body as a fenced code block, with a fence longer than
// any run of backticks in it.
func writeFenced(b *strings.Builder, lang, body string) {
	fence := "```"
	for strings.Contains(body, fence) {
		fence += "`"
	}
	fmt.Fprintf(b, "%s%s\n%s%s\n\n", fence, lang, body, fence)
}

// mdCode makes s safe inside a single-backtick code span.
func mdCode(s string) string {
	return strings.ReplaceAll(s, "`", "'")
}
