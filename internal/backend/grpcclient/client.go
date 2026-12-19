package grpcclient

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"mangahub/internal/models"
	"mangahub/proto/catalogpb"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type CatalogClient struct {
	conn    *grpc.ClientConn
	client  catalogpb.CatalogServiceClient
	timeout time.Duration
}

func NewCatalogClient(target string, timeout time.Duration) (*CatalogClient, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create grpc client: %w", err)
	}
	return &CatalogClient{
		conn:    conn,
		client:  catalogpb.NewCatalogServiceClient(conn),
		timeout: timeout,
	}, nil
}

func (c *CatalogClient) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func (c *CatalogClient) SearchManga(ctx context.Context, query, genre, statusFilter string) ([]models.Manga, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.SearchManga(callCtx, &catalogpb.SearchMangaRequest{
		Query:  query,
		Genre:  genre,
		Status: statusFilter,
	})
	if err != nil {
		return nil, err
	}

	items := make([]models.Manga, 0, len(resp.GetItems()))
	for _, pm := range resp.GetItems() {
		items = append(items, fromProto(pm))
	}
	return items, nil
}

func (c *CatalogClient) GetManga(ctx context.Context, id string) (models.Manga, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.GetManga(callCtx, &catalogpb.GetMangaRequest{Id: id})
	if err != nil {
		return models.Manga{}, err
	}
	return fromProto(resp.GetManga()), nil
}

func (c *CatalogClient) UpdateChapters(ctx context.Context, id string, totalChapters int) (models.Manga, error) {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	resp, err := c.client.UpdateChapters(callCtx, &catalogpb.UpdateChaptersRequest{
		Id:            id,
		TotalChapters: int32(totalChapters),
	})
	if err != nil {
		return models.Manga{}, err
	}
	return fromProto(resp.GetManga()), nil
}

func (c *CatalogClient) Ping(ctx context.Context) error {
	callCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, err := c.client.SearchManga(callCtx, &catalogpb.SearchMangaRequest{Query: "one"})
	return err
}

func MapGRPCError(err error) (int, string) {
	st, ok := status.FromError(err)
	if !ok {
		return http.StatusServiceUnavailable, "catalog service unavailable"
	}
	switch st.Code() {
	case codes.NotFound:
		return http.StatusNotFound, st.Message()
	case codes.InvalidArgument:
		return http.StatusBadRequest, st.Message()
	case codes.DeadlineExceeded, codes.Unavailable:
		return http.StatusServiceUnavailable, "catalog service unavailable (timeout or stopped)"
	default:
		return http.StatusServiceUnavailable, "catalog service error: " + st.Message()
	}
}

func fromProto(pm *catalogpb.Manga) models.Manga {
	if pm == nil {
		return models.Manga{}
	}
	genres := make([]string, len(pm.GetGenres()))
	copy(genres, pm.GetGenres())
	return models.Manga{
		ID:            pm.GetId(),
		Title:         pm.GetTitle(),
		Author:        pm.GetAuthor(),
		Genres:        genres,
		Status:        pm.GetStatus(),
		TotalChapters: int(pm.GetTotalChapters()),
		Description:   pm.GetDescription(),
	}
}
