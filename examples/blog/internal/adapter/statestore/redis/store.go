package redis

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// opTimeout bounds every call whatever the caller's deadline: the state store
// is a cache and a session index in front of request handlers, and a frozen
// Redis used to hold each request for its whole route timeout (2026-10-05:
// bids in a live auction waited ~10 s on the company-modules cache). After a
// failure the store answers ErrUnavailable at once for backoff, so callers
// fall back (cache miss, session grace) without paying the timeout again.
const (
	opTimeout = 250 * time.Millisecond
	backoff   = 5 * time.Second
)

// ErrUnavailable: Redis failed recently; the call was not tried.
var ErrUnavailable = errors.New("state store unavailable")

// Store implements port.StateStore using Redis.
// TTL=0 means no expiry.
type Store struct {
	client    *redis.Client
	downUntil atomic.Int64
}

func (s *Store) begin(ctx context.Context) (context.Context, context.CancelFunc, error) {
	if time.Now().UnixNano() < s.downUntil.Load() {
		return nil, nil, ErrUnavailable
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < opTimeout {
		ctx, cancel := context.WithCancel(ctx)
		return ctx, cancel, nil
	}
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	return ctx, cancel, nil
}

func (s *Store) note(err error) error {
	if err != nil && !errors.Is(err, redis.Nil) && !errors.Is(err, context.Canceled) {
		s.downUntil.Store(time.Now().Add(backoff).UnixNano())
	}
	return err
}

func New(client *redis.Client) *Store {
	return &Store{client: client}
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	val, err := s.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	return val, s.note(err)
}

func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	return s.note(s.client.Set(ctx, key, value, ttl).Err())
}

// Take reads and deletes key in one step (GETDEL): a one-time value — a
// WebSocket ticket — redeemed by two replicas at once goes to one of them.
func (s *Store) Take(ctx context.Context, key string) ([]byte, error) {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	val, err := s.client.GetDel(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	return val, s.note(err)
}

// SetAdd adds member to the set at key and gives the set ttl, in one MULTI:
// sign-ins of one user on several replicas at once each add their own id (the
// per-user session index), and no member sits in a set without an expiry.
func (s *Store) SetAdd(ctx context.Context, key, member string, ttl time.Duration) error {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	_, err = s.client.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.SAdd(ctx, key, member)
		if ttl > 0 {
			p.Expire(ctx, key, ttl)
		}
		return nil
	})
	return s.note(err)
}

// SetRemove removes member from the set at key (SREM); Redis deletes a set
// left empty.
func (s *Store) SetRemove(ctx context.Context, key, member string) error {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	return s.note(s.client.SRem(ctx, key, member).Err())
}

// SetMembers lists the set at key (SMEMBERS); none when it does not exist.
func (s *Store) SetMembers(ctx context.Context, key string) ([]string, error) {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	members, err := s.client.SMembers(ctx, key).Result()
	return members, s.note(err)
}

// SetTake returns the members of the set at key and deletes it, in one MULTI:
// a member added a moment later starts a fresh set instead of being deleted
// unread (logout-all against a sign-in).
func (s *Store) SetTake(ctx context.Context, key string) ([]string, error) {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	var members *redis.StringSliceCmd
	_, err = s.client.TxPipelined(ctx, func(p redis.Pipeliner) error {
		members = p.SMembers(ctx, key)
		p.Del(ctx, key)
		return nil
	})
	if err != nil {
		return nil, s.note(err)
	}
	return members.Val(), nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	ctx, cancel, err := s.begin(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	return s.note(s.client.Del(ctx, key).Err())
}
