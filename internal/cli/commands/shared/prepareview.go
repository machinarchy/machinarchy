package shared

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// WritePreparation prints what hosts prepare changes: every line of every host,
// none shortened or only counted, and characters nobody sees spelled out. names maps a host ID to its name.
func WritePreparation(out io.Writer, input api.PrepareInput, names map[string]string) {
	if len(input.Assignments) > 0 {
		from := make([]string, len(input.Assignments))
		for i, assignment := range input.Assignments {
			from[i] = fmt.Sprintf("%s, revision %d", sanitize.Line(assignment.Name), assignment.Revision)
		}
		WriteLine(out, "For "+strings.Join(from, "; "))
	}
	// Its login can do everything on these hosts.
	sudo := sanitize.Visible(input.Profile)
	if access := input.Access; access != nil {
		sudo = fmt.Sprintf("%s, login %s, revision %d", sanitize.Visible(access.Name), sanitize.Visible(access.User), access.Revision)
	}
	WriteLine(out, "Signs in once with sudo, with the access entry "+sudo)
	added, root := false, false
	for _, list := range input.Lists {
		hosts := make([]string, len(list.Hosts))
		for i, id := range list.Hosts {
			if hosts[i] = sanitize.Line(names[id]); hosts[i] == "" {
				hosts[i] = sanitize.Line(id)
			}
		}
		WriteLine(out, "")
		WriteLine(out, "  "+strings.Join(hosts, ", ")+"   "+prepareState(list, input.Remove))
		access := "may use the root service"
		if input.Remove {
			access = "may no longer use the root service"
		}
		WriteLine(out, fmt.Sprintf("      login %s %s (access entry of the host, revision %d)", sanitize.Visible(list.Login.User), access, list.Login.Revision))
		rows := prepareRows(list)
		width := 0
		for _, row := range rows {
			width = min(max(width, len([]rune(row[1]))), 60)
		}
		for _, row := range rows {
			WriteLine(out, strings.TrimRight(fmt.Sprintf("      %-4s   %-*s   %s", row[0], width, row[1], row[2]), " "))
		}
		if len(rows) == 0 {
			WriteLine(out, "      its list allows nothing")
		}
		added = added || len(list.Add) > 0
		for _, line := range list.Add {
			root = root || line.Root
		}
	}
	WriteLine(out, "")
	if added {
		WriteLine(out, "These lines stay. From then on Machinarchy can change what they name as root, also with other content than today.")
	}
	if root {
		WriteLine(out, "Careful: a line marked \"amounts to root\" is a known way to all of root. Other lines can lead there too.")
	}
}

func prepareState(list api.PrepareList, remove bool) string {
	switch {
	case remove && list.AfterSum == "none":
		return "the root service and its list are taken away"
	case remove:
		return "the root service is taken away; what was written by hand stays in the file"
	case !list.Service:
		return "not prepared yet: the root service is installed"
	case len(list.Add)+len(list.Drop) == 0:
		return "prepared; gets the server's program and key, its list stays"
	}

	return "prepared"
}

func prepareRows(list api.PrepareList) [][3]string {
	var rows [][3]string
	row := func(what string, line api.AllowLine, about string) {
		if line.Root {
			about += ", amounts to root"
		}
		rows = append(rows, [3]string{what, sanitize.Visible(line.Line), about})
	}
	for _, line := range list.Keep {
		if line.From == "hand" {
			row("keep", line, "by hand")
		} else {
			row("keep", line, "by hosts prepare")
		}
	}
	for _, line := range list.Add {
		if line.From == "assignment" {
			row("add", line, "for the assignment")
		} else {
			row("add", line, "with --allow")
		}
	}
	for _, line := range list.Drop {
		rows = append(rows, [3]string{"drop", sanitize.Visible(line), ""})
	}

	return rows
}

// PrepareConfirmName is what the only owner types to confirm a preparation: the
// host, for several hosts the assignment it is for, and without one their number.
func PrepareConfirmName(input api.PrepareInput, hosts []string) string {
	switch {
	case len(hosts) == 1:
		return hosts[0]
	case len(input.Assignments) == 1:
		return input.Assignments[0].Name
	}

	return strconv.Itoa(len(hosts))
}

// PrepareHostNames maps the IDs of a run's hosts to their names.
func PrepareHostNames(op *api.Operation) map[string]string {
	names := make(map[string]string, len(op.Status.Targets))
	for _, target := range op.Status.Targets {
		names[target.Spec.HostID] = target.Spec.DisplayName
	}

	return names
}
