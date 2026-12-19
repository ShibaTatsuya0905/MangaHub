package catalog

import (
	"context"
	"errors"
	"strings"

	"mangahub/internal/models"
	"mangahub/proto/catalogpb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	catalogpb.UnimplementedCatalogServiceServer
	store *Store
}

func NewServer(store *Store) *Server {
	return &Server{store: store}
}

func (s *Server) SearchManga(ctx context.Context, req *catalogpb.SearchMangaRequest) (*catalogpb.SearchMangaResponse, error) {
	items, err := s.store.SearchManga(ctx, req.GetQuery(), req.GetGenre(), req.GetStatus())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "search manga: %v", err)
	}
	out := make([]*catalogpb.Manga, 0, len(items))
	for _, m := range items {
		out = append(out, toProtoManga(m))
	}
	return &catalogpb.SearchMangaResponse{Items: out}, nil
}

func (s *Server) GetManga(ctx context.Context, req *catalogpb.GetMangaRequest) (*catalogpb.GetMangaResponse, error) {
	if strings.TrimSpace(req.GetId()) == "" {
		return nil, status.Error(codes.InvalidArgument, "manga id is required")
	}
	m, err := s.store.GetManga(ctx, req.GetId())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, status.Error(codes.NotFound, "manga not found")
		}
		if errors.Is(err, ErrInvalidInput) {
			return nil, status.Error(codes.InvalidArgument, "invalid manga id")
		}
		return nil, status.Errorf(codes.Internal, "get manga: %v", err)
	}
	return &catalogpb.GetMangaResponse{Manga: toProtoManga(m)}, nil
}

func (s *Server) UpdateChapters(ctx context.Context, req *catalogpb.UpdateChaptersRequest) (*catalogpb.UpdateChaptersResponse, error) {
	if strings.TrimSpace(req.GetId()) == "" {
		return nil, status.Error(codes.InvalidArgument, "manga id is required")
	}
	m, err := s.store.UpdateChapters(ctx, req.GetId(), int(req.GetTotalChapters()))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, status.Error(codes.NotFound, "manga not found")
		}
		if errors.Is(err, ErrInvalidInput) {
			return nil, status.Error(codes.InvalidArgument, "invalid chapter count")
		}
		return nil, status.Errorf(codes.Internal, "update chapters: %v", err)
	}
	return &catalogpb.UpdateChaptersResponse{Manga: toProtoManga(m)}, nil
}

func toProtoManga(m models.Manga) *catalogpb.Manga {
	genres := make([]string, len(m.Genres))
	copy(genres, m.Genres)
	return &catalogpb.Manga{
		Id:            m.ID,
		Title:         m.Title,
		Author:        m.Author,
		Genres:        genres,
		Status:        m.Status,
		TotalChapters: int32(m.TotalChapters),
		Description:   m.Description,
	}
}
