package port

//go:generate go run go.uber.org/mock/mockgen@latest -source=$GOFILE -destination=mocks/mock_$GOFILE -package=mocks
import (
	"context"

	"github.com/example/blog/internal/domain"
)

// PostTagRepository defines storage operations for PostTag
type PostTagRepository interface {
	Save(ctx context.Context, entity *domain.PostTag) error
	SaveBatch(ctx context.Context, entities []*domain.PostTag) error
	FindByID(ctx context.Context, id string) (*domain.PostTag, error)
	Delete(ctx context.Context, id string) error
	Insert(ctx context.Context, entity *domain.PostTag) error
	Update(ctx context.Context, entity *domain.PostTag) error
	LockByID(ctx context.Context, id string) (*domain.PostTag, error)
	DeleteByPost(ctx context.Context, postID string) (int64, error)
	DeleteByTag(ctx context.Context, tagID string) (int64, error)
	ListAll(ctx context.Context, offset int, limit int) ([]domain.PostTag, error)
}
