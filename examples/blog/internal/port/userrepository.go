package port

//go:generate go run go.uber.org/mock/mockgen@latest -source=$GOFILE -destination=mocks/mock_$GOFILE -package=mocks
import (
	"context"

	"github.com/example/blog/internal/domain"
)

// UserRepository defines storage operations for User
type UserRepository interface {
	Save(ctx context.Context, entity *domain.User) error
	SaveBatch(ctx context.Context, entities []*domain.User) error
	FindByID(ctx context.Context, id string) (*domain.User, error)
	Delete(ctx context.Context, id string) error
	Insert(ctx context.Context, entity *domain.User) error
	Update(ctx context.Context, entity *domain.User) error
	LockByID(ctx context.Context, id string) (*domain.User, error)
	FindByEmail(ctx context.Context, email string) (*domain.User, error)
	ListAll(ctx context.Context, offset int, limit int) ([]domain.User, error)
}
