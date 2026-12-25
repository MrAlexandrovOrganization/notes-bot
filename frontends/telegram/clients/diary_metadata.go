package clients

import (
	"context"
	pb "notes-bot/proto/notes"
)

// Only the review store supplies the validated calendar date. Use Core's
// original, unstripped bytes and compare-and-swap revision for the whole file.
func (c *CoreClient) ReadDiaryMarkdown(ctx context.Context, date string) (string, string, error) {
	snapshot, err := c.stub.ReadMarkdown(ctx, &pb.ReadMarkdownRequest{Relpath: "Daily/" + date + ".md"})
	if err != nil {
		return "", "", err
	}
	return snapshot.Content, snapshot.Revision, nil
}
func (c *CoreClient) ReplaceDiaryMarkdown(ctx context.Context, date, revision, content string) error {
	_, err := c.stub.ReplaceMarkdown(ctx, &pb.ReplaceMarkdownRequest{Relpath: "Daily/" + date + ".md", ExpectedRevision: revision, Content: content})
	return err
}
