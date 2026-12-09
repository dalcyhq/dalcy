package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"strings"
)

// guideFiles holds the prose topics. They are the only copy of the agent instructions; `dalcy guide` prints them.
//
//go:embed guide/*.md
var guideFiles embed.FS

// topic is one section of the guide. text returns its body.
type topic struct {
	name, summary string
	text          func() (string, error)
}

// guideTopics lists the topics in the order `dalcy guide` prints them.
func guideTopics() []topic {
	file := func(name string) func() (string, error) {
		return func() (string, error) {
			b, err := guideFiles.ReadFile("guide/" + name + ".md")
			return string(b), err
		}
	}
	return []topic{
		{"workflow", "the editing loop: look, check, preview, render, verify", file("workflow")},
		{"project", "the project file: fields, rules, effects and ops", file("project")},
		{"checks", "what verify checks and how to compare the sheet with the request", file("checks")},
		{"commands", "every command with its flags", commandsText},
	}
}

// commandsText describes every command from the commands table and the flags each one registers.
func commandsText() (string, error) {
	var b strings.Builder
	for _, c := range commands {
		fmt.Fprintf(&b, "## %s\n\n", c.name)
		for line := range strings.SplitSeq(c.synopsis, "\n") {
			fmt.Fprintf(&b, "    %s\n", line)
		}
		b.WriteString("\n")
		(&app{}).newFlags(c.name).VisitAll(func(f *flag.Flag) {
			dash := "--"
			if len(f.Name) == 1 {
				dash = "-"
			}
			fmt.Fprintf(&b, "- `%s%s`: %s", dash, f.Name, f.Usage)
			if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" {
				fmt.Fprintf(&b, " (default %s)", f.DefValue)
			}
			b.WriteString("\n")
		})
		b.WriteString("\n")
	}
	return b.String(), nil
}

// guide prints the named topics, or all of them, or with --list the topic names.
func (a *app) guide(names []string) int {
	topics := guideTopics()
	if a.list {
		for _, t := range topics {
			fmt.Fprintf(a.stdout, "%s\t%s\n", t.name, t.summary)
		}
		return exitOK
	}
	var chosen []topic
	for _, name := range names {
		i := indexOfTopic(topics, name)
		if i < 0 {
			valid := make([]string, len(topics))
			for j, t := range topics {
				valid[j] = t.name
			}
			return a.fail(exitProject, "usage", fmt.Errorf("unknown topic %q; use %s", name, strings.Join(valid, ", ")))
		}
		chosen = append(chosen, topics[i])
	}
	if len(chosen) == 0 {
		chosen = topics
	}
	for i, t := range chosen {
		body, err := t.text()
		if err != nil {
			return a.fail(exitProject, "guide", errors.New("cannot read topic "+t.name+": "+err.Error()))
		}
		if i > 0 {
			fmt.Fprintln(a.stdout)
		}
		fmt.Fprintf(a.stdout, "# %s\n\n%s", t.name, strings.TrimRight(body, "\n")+"\n")
	}
	return exitOK
}

func indexOfTopic(topics []topic, name string) int {
	for i, t := range topics {
		if t.name == name {
			return i
		}
	}
	return -1
}
