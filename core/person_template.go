package core

import (
	_ "embed"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"

	pb "notes-bot/proto/notes"
)

//go:embed templates/people.md
var defaultPersonTemplate string

// Only read fields needed for identity. In particular, "title" is not
// authoritative: it can be out of date after an Obsidian rename.
type personHeader struct {
	ID      string    `yaml:"notes_person_id"`
	Aliases yaml.Node `yaml:"aliases"`
	Title   yaml.Node `yaml:"title"`
	Birth   yaml.Node `yaml:"birth"`
}

func splitPersonCard(content string) (header, body string) {
	text := strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", text
	}
	start := 0
	for line := range strings.SplitAfterSeq(rest, "\n") {
		if strings.TrimSpace(line) == "---" && strings.HasPrefix(line, "---") {
			return rest[:start], rest[start+len(line):]
		}
		start += len(line)
	}
	return "", text
}

func validPersonID(id string) bool {
	value, err := uuid.Parse(id)
	return err == nil && value != uuid.Nil && value.String() == id
}

func personMetadata(name string, data []byte) *pb.PersonCard {
	card := &pb.PersonCard{Name: name}
	header, body := splitPersonCard(string(data))
	var fields personHeader
	if yaml.Unmarshal([]byte(header), &fields) == nil {
		if validPersonID(fields.ID) {
			card.Id = fields.ID
		}
		var aliases []*yaml.Node
		switch fields.Aliases.Kind {
		case yaml.SequenceNode:
			aliases = fields.Aliases.Content
		case yaml.ScalarNode:
			aliases = []*yaml.Node{&fields.Aliases}
		}
		for _, item := range aliases {
			if item.Kind == yaml.ScalarNode && item.ShortTag() == "!!str" && len(item.Value) <= 480 && strings.TrimSpace(item.Value) != "" && len(card.Aliases) < 64 {
				card.Aliases = append(card.Aliases, strings.TrimSpace(item.Value))
			}
		}
	}
	// Identical skeletons and the date in their front matter do not identify
	// anyone. Populated titles or birth dates also distinguish legacy cards.
	for _, field := range []*yaml.Node{&fields.Title, &fields.Birth} {
		if field.Kind == yaml.ScalarNode && field.ShortTag() != "!!null" && strings.TrimSpace(field.Value) != "" {
			card.Revision = taskContentHash(data)
			return card
		}
	}
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#") && strings.Trim(line, "-* _\t") != "" {
			card.Revision = taskContentHash(data)
			break
		}
	}
	return card
}

func renderPersonCard(template, date, id string) (string, error) {
	if strings.TrimSpace(template) == "" {
		template = defaultPersonTemplate
	}
	header, body := splitPersonCard(template)
	if header == "" && strings.HasPrefix(strings.TrimSpace(body), "---") {
		return "", status.Error(codes.FailedPrecondition, "invalid person template")
	}
	var fields map[string]any
	if yaml.Unmarshal([]byte(header), &fields) != nil {
		return "", status.Error(codes.FailedPrecondition, "invalid person template")
	}
	if _, ok := fields["notes_person_id"]; ok {
		return "", status.Error(codes.FailedPrecondition, "person template contains an identity")
	}
	if date == "" {
		header = strings.ReplaceAll(header, `"[[{{date}}]]"`, `""`)
		header = strings.ReplaceAll(header, `[[{{date}}]]`, "")
	}
	header = strings.ReplaceAll(header, "{{date}}", date)
	body = strings.ReplaceAll(body, "{{date}}", date)
	const heading = "## Взаимодействия"
	hasHeading := false
	for line := range strings.SplitSeq(body, "\n") {
		if strings.TrimSpace(line) == heading {
			hasHeading = true
			break
		}
	}
	if !hasHeading {
		trimmed := strings.TrimRight(body, " \t\n")
		if prefix, ok := strings.CutSuffix(trimmed, "\n---"); ok {
			body = strings.TrimRight(prefix, " \t\n") + "\n\n" + heading + "\n\n---\n"
		} else {
			body = trimmed + "\n\n" + heading + "\n"
		}
	}
	return "---\nnotes_person_id: " + id + "\n" + header + "---\n" + body, nil
}
