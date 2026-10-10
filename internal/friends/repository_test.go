package friends

import (
	"context"
	"errors"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/o-daniel-guan/upside-down-lobby/internal/message"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
)

func newRepo(t *testing.T) (*Repository, *message.Repository) {
	t.Helper()
	db := store.NewTestDB(t)
	for id, name := range map[int64]string{1: "玩家1", 2: "玩家2", 3: "玩家3"} {
		if _, err := db.Exec(`INSERT INTO users (id, username, nickname) VALUES (?, ?, ?)`, id, name, name); err != nil {
			t.Fatalf("seed user %d: %v", id, err)
		}
	}
	return NewRepository(db.DB), message.NewRepository(db.DB)
}

func TestRequestAcceptedList(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()

	relation, err := repo.SendRequest(ctx, 1, 2)
	if err != nil || relation != RelationPendingOut {
		t.Fatalf("request = %v %v", relation, err)
	}
	// Idempotent: a second request keeps the same state.
	if again, err := repo.SendRequest(ctx, 1, 2); err != nil || again != RelationPendingOut {
		t.Fatalf("second request = %v %v", again, err)
	}
	if in, err := repo.Relation(ctx, 2, 1); err != nil || in != RelationPendingIn {
		t.Fatalf("addressee view = %v %v", in, err)
	}

	if err := repo.Respond(ctx, 2, 1, true); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if both, err := repo.Relation(ctx, 2, 1); err != nil || both != RelationAccepted {
		t.Fatalf("relation after accept = %v %v", both, err)
	}
	friends, err := repo.List(ctx, 1)
	if err != nil || len(friends) != 1 || friends[0].ID != 2 || friends[0].Nickname != "玩家2" {
		t.Fatalf("list = %#v %v", friends, err)
	}
	// Symmetric list.
	mine, err := repo.List(ctx, 2)
	if err != nil || len(mine) != 1 || mine[0].ID != 1 {
		t.Fatalf("symmetric list = %#v %v", mine, err)
	}
}

func TestRequestValidation(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	if _, err := repo.SendRequest(ctx, 1, 1); !errors.Is(err, ErrSelf) {
		t.Fatalf("self = %v", err)
	}
	if _, err := repo.SendRequest(ctx, 1, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing user = %v", err)
	}
}

func TestDeclineAllowsRetry(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	if _, err := repo.SendRequest(ctx, 1, 2); err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := repo.Respond(ctx, 2, 1, false); err != nil {
		t.Fatalf("decline: %v", err)
	}
	if err := repo.Respond(ctx, 2, 1, false); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("second decline = %v, want ErrNoRequest", err)
	}
	// A declined pair may be requested again.
	if again, err := repo.SendRequest(ctx, 1, 2); err != nil || again != RelationPendingOut {
		t.Fatalf("retry after decline = %v %v", again, err)
	}
}

func TestRespondRequiresPendingRequestAddressedToMe(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	if _, err := repo.SendRequest(ctx, 1, 2); err != nil {
		t.Fatalf("request: %v", err)
	}
	// 玩家3 cannot answer a request addressed to 玩家2…
	if err := repo.Respond(ctx, 3, 1, true); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("stranger respond = %v", err)
	}
	// …nor may the requester self-accept.
	if err := repo.Respond(ctx, 1, 1, true); !errors.Is(err, ErrNoRequest) {
		t.Fatalf("self respond = %v", err)
	}
}

func TestRemoveDeletesEitherDirection(t *testing.T) {
	repo, _ := newRepo(t)
	ctx := context.Background()
	if _, err := repo.SendRequest(ctx, 1, 2); err != nil {
		t.Fatalf("request: %v", err)
	}
	if err := repo.Respond(ctx, 2, 1, true); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := repo.Remove(ctx, 1, 2); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if relation, err := repo.Relation(ctx, 1, 2); err != nil || relation != RelationNone {
		t.Fatalf("relation after remove = %v %v", relation, err)
	}
}

func TestPrivateMessageRequiresFriendship(t *testing.T) {
	repo, messages := newRepo(t)
	ctx := context.Background()
	notify := func(ctx context.Context, senderID, receiverID uint64, subject, content string) error {
		_, err := messages.NotifyKind(ctx, senderID, receiverID, message.TypeFriendMessage, subject, content, nil)
		return err
	}

	if err := repo.SendMessage(ctx, 1, 2, "你好", notify); !errors.Is(err, ErrNotFriends) {
		t.Fatalf("stranger message = %v, want ErrNotFriends", err)
	}
	if _, err := repo.SendRequest(ctx, 1, 2); err != nil {
		t.Fatalf("request: %v", err)
	}
	// Pending is not enough.
	if err := repo.SendMessage(ctx, 1, 2, "你好", notify); !errors.Is(err, ErrNotFriends) {
		t.Fatalf("pending message = %v", err)
	}
	if err := repo.Respond(ctx, 2, 1, true); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := repo.SendMessage(ctx, 1, 2, "  打一局？  ", notify); err != nil {
		t.Fatalf("friend message: %v", err)
	}
	inbox, err := messages.Inbox(ctx, 2, "all", 1, 20, message.TypeFriendMessage)
	if err != nil || len(inbox.Messages) != 1 {
		t.Fatalf("inbox = %#v %v", inbox, err)
	}
	if inbox.Messages[0].Content != "打一局？" || inbox.Messages[0].SenderID == nil || *inbox.Messages[0].SenderID != 1 {
		t.Fatalf("delivered = %#v", inbox.Messages[0])
	}
	if err := repo.SendMessage(ctx, 1, 2, "   ", notify); !errors.Is(err, ErrEmptyMessage) {
		t.Fatalf("empty message = %v", err)
	}
}
