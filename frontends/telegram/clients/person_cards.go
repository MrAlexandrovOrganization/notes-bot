package clients

import (
	"context"

	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/internal/personcard"
	pb "notes-bot/proto/notes"
)

func (c *CoreClient) PersonCards(ctx context.Context) ([]personcard.Card, error) {
	response, err := c.stub.ListPersonCards(ctx, &emptypb.Empty{})
	if err != nil {
		return nil, err
	}
	cards := make([]personcard.Card, 0, len(response.Cards))
	for _, entry := range response.Cards {
		cards = append(cards, personcard.Card{Name: entry.Name, ID: entry.Id, Revision: entry.Revision, Aliases: entry.Aliases})
	}
	return cards, nil
}

func (c *CoreClient) CreatePersonCard(ctx context.Context, name, date, id string) error {
	_, err := c.stub.CreatePersonCard(ctx, &pb.CreatePersonCardRequest{Name: name, Date: date, Id: id})
	return err
}
