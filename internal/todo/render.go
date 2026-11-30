package todo

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type RenderOptions struct {
	Filter      Filter
	Counts      Counts
	GeneratedAt string
	Truncated   bool
}

// forest is the hierarchy view used by both the JSON filter and Markdown
// rendering. A node whose parent is absent from the input is promoted to a
// root, so filtered responses are always renderable as a forest.
type forest struct {
	roots    []Task
	children map[string][]Task
	all      []Task
}

func buildForest(tasks []Task, sortMode string) forest {
	out := forest{
		children: make(map[string][]Task, len(tasks)),
		all:      tasks,
	}
	byID := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		byID[task.ID] = true
	}
	for _, task := range tasks {
		if task.ParentID == nil || *task.ParentID == task.ID || !byID[*task.ParentID] {
			out.roots = append(out.roots, task)
			continue
		}
		out.children[*task.ParentID] = append(out.children[*task.ParentID], task)
	}

	lessRoot, lessChild := lessDue, lessDue
	if sortMode == "position" {
		lessRoot, lessChild = lessPositionRoot, lessPositionChild
	}
	sort.SliceStable(out.roots, func(i, j int) bool {
		return lessRoot(out.roots[i], out.roots[j])
	})
	for parentID := range out.children {
		siblings := out.children[parentID]
		sort.SliceStable(siblings, func(i, j int) bool {
			return lessChild(siblings[i], siblings[j])
		})
		out.children[parentID] = siblings
	}
	return out
}

func (f forest) flatten() []Task {
	out := make([]Task, 0, len(f.all))
	visited := make(map[string]bool, len(f.all))
	var walk func(Task)
	walk = func(task Task) {
		if visited[task.ID] {
			return
		}
		visited[task.ID] = true
		out = append(out, CloneTask(task))
		for _, child := range f.children[task.ID] {
			walk(child)
		}
	}
	for _, root := range f.roots {
		walk(root)
	}
	// Corrupt cyclic input cannot reach a root. Keep the data visible rather
	// than dropping it; the store rejects those files on load.
	for _, task := range f.all {
		if !visited[task.ID] {
			walk(task)
		}
	}
	return out
}

func FilterTasks(tasks []Task, filter Filter) []Task {
	return FilterTasksAt(tasks, filter, time.Now())
}

// FilterTasksAt is the deterministic form used by tests and by callers that
// already computed "today" (for example the HTTP handler building counts).
// The result is a pre-order forest: a root followed by its children.
func FilterTasksAt(tasks []Task, filter Filter, now time.Time) []Task {
	f := filter.Normalized()
	location := f.Location
	if location == nil {
		location = time.UTC
	}
	now = now.In(location)
	today := now.Format(DueDateLayout)
	limit := now.AddDate(0, 0, f.DueDays).Format(DueDateLayout)
	matched := make([]Task, 0, len(tasks))
	for _, task := range tasks {
		if f.Tag != "" && !containsTag(task.Tags, f.Tag) {
			continue
		}
		switch f.Status {
		case "all":
			// Every task, regardless of status.
		case "done":
			if !task.Done {
				continue
			}
		case "due_soon", "overdue":
			if task.Done {
				continue
			}
			due, ok := DueDateOf(task)
			if !ok {
				continue
			}
			if f.Status == "overdue" && !isOverdue(due, today) {
				continue
			}
			if f.Status == "due_soon" && !isDueSoon(due, today, limit) {
				continue
			}
		default:
			if task.Done {
				continue
			}
		}
		matched = append(matched, CloneTask(task))
	}
	return buildForest(matched, f.Sort).flatten()
}

// SortTasks keeps the legacy deterministic order: open tasks first, deadlines
// ascending, then by primary tag/creation; done tasks by completion time.
func SortTasks(tasks []Task) []Task {
	out := CloneTasks(tasks)
	sort.SliceStable(out, func(i, j int) bool {
		return lessDue(out[i], out[j])
	})
	return out
}

func lessDue(a, b Task) bool {
	if a.Done != b.Done {
		return !a.Done
	}
	if !a.Done {
		da, aHasDue := DueDateOf(a)
		db, bHasDue := DueDateOf(b)
		if aHasDue != bHasDue {
			return aHasDue
		}
		if aHasDue && da != db {
			return da < db
		}
		ta, tb := primaryTag(a), primaryTag(b)
		if ta == "" && tb != "" {
			return false
		}
		if ta != "" && tb == "" {
			return true
		}
		if ta != tb {
			return ta < tb
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return a.ID < b.ID
	}

	if a.DoneAt == nil && b.DoneAt != nil {
		return false
	}
	if a.DoneAt != nil && b.DoneAt == nil {
		return true
	}
	if a.DoneAt != nil && b.DoneAt != nil && *a.DoneAt != *b.DoneAt {
		return *a.DoneAt > *b.DoneAt
	}
	return a.ID < b.ID
}

func lessPositionRoot(a, b Task) bool {
	if a.Done != b.Done {
		return !a.Done
	}
	return lessPosition(a, b)
}

func lessPositionChild(a, b Task) bool {
	return lessPosition(a, b)
}

func lessPosition(a, b Task) bool {
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	if a.CreatedAt != b.CreatedAt {
		return a.CreatedAt < b.CreatedAt
	}
	return a.ID < b.ID
}

func RenderMarkdown(tasks []Task, options RenderOptions) string {
	f := options.Filter.Normalized()
	ordered := buildForest(tasks, f.Sort)
	open, done := splitRootsByStatus(ordered.roots)

	var b strings.Builder
	heading := "# Todos"
	if f.Tag != "" {
		heading += " — #" + f.Tag
	}
	fmt.Fprintf(&b, "%s\n\n", heading)
	fmt.Fprintf(&b, "> %d abiertas · %d hechas · %s\n", options.Counts.Open, options.Counts.Done, options.GeneratedAt)
	if f.Tag != "" {
		fmt.Fprintf(&b, "> tag: #%s\n", f.Tag)
	}
	if options.Truncated {
		b.WriteString("> Lista truncada.\n")
	}
	b.WriteString("\n")

	if f.Tag != "" {
		renderFlat(&b, ordered, open, done, f.Status, f.Tag)
	} else {
		renderGroups(&b, ordered, open, done, f.Status)
	}

	return strings.TrimRight(b.String(), "\n") + "\n"
}

func renderFlat(b *strings.Builder, ordered forest, open, done []Task, status, skipTag string) {
	if len(open) == 0 && len(done) == 0 {
		b.WriteString("_No hay tareas._\n")
		return
	}
	if len(open) == 0 && status != "all" && status != "done" {
		b.WriteString("_No hay tareas._\n")
		return
	}
	for _, task := range open {
		writeRoot(b, ordered, task, skipTag, 0)
	}
	if status != "open" && len(done) > 0 {
		if len(open) > 0 {
			b.WriteString("\n")
		}
		for _, task := range done {
			writeRoot(b, ordered, task, skipTag, 0)
		}
	}
}

func renderGroups(b *strings.Builder, ordered forest, open, done []Task, status string) {
	wroteSection := false
	current := ""
	for _, task := range open {
		tag := primaryTag(task)
		if !wroteSection || tag != current {
			if wroteSection {
				b.WriteString("\n")
			}
			if tag == "" {
				b.WriteString("## Sin etiqueta\n")
			} else {
				fmt.Fprintf(b, "## #%s\n", tag)
			}
			current = tag
			wroteSection = true
		}
		writeRoot(b, ordered, task, tag, 0)
	}

	if status != "open" && len(done) > 0 {
		if wroteSection {
			b.WriteString("\n")
		}
		b.WriteString("## Hechas\n")
		for _, task := range done {
			writeRoot(b, ordered, task, primaryTag(task), 0)
		}
		wroteSection = true
	}
	if !wroteSection {
		b.WriteString("_No hay tareas._\n")
	}
}

func writeRoot(b *strings.Builder, ordered forest, task Task, skipTag string, depth int) {
	writeTask(b, task, skipTag, depth)
	for _, child := range ordered.children[task.ID] {
		writeRoot(b, ordered, child, skipTag, depth+1)
	}
}

func writeTask(b *strings.Builder, task Task, skipTag string, depth int) {
	marker := "[ ]"
	if task.Done {
		marker = "[x]"
	}
	indent := strings.Repeat("  ", depth)
	fmt.Fprintf(b, "%s- %s %s", indent, marker, escapeMarkdown(task.Title))
	for _, tag := range task.Tags {
		if skipTag != "" && tag == skipTag {
			continue
		}
		fmt.Fprintf(b, " #%s", tag)
	}
	if due, ok := DueDateOf(task); ok {
		fmt.Fprintf(b, " (vence %s)", due)
	}
	b.WriteString("\n")
	if task.Details != "" {
		detailsIndent := strings.Repeat("  ", depth+1)
		for _, line := range strings.Split(task.Details, "\n") {
			fmt.Fprintf(b, "%s%s\n", detailsIndent, escapeDetails(line))
		}
	}
}

func splitRootsByStatus(tasks []Task) ([]Task, []Task) {
	var open, done []Task
	for _, task := range tasks {
		if task.Done {
			done = append(done, task)
		} else {
			open = append(open, task)
		}
	}
	return open, done
}

func primaryTag(task Task) string {
	if len(task.Tags) == 0 {
		return ""
	}
	return task.Tags[0]
}

func containsTag(tags []string, wanted string) bool {
	for _, tag := range tags {
		if tag == wanted {
			return true
		}
	}
	return false
}

func escapeDetails(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '#':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func escapeMarkdown(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	var b strings.Builder
	for _, r := range value {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '#':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
