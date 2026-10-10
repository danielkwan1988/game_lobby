package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/auth"
	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
	_ "modernc.org/sqlite"
)

func main() {
	path := flag.String("db", "", "isolated test database")
	secret := flag.String("secret", "", "test signing secret")
	adminEmail := flag.String("admin-email", "", "existing isolated-test super administrator")
	flag.Parse()
	if *path == "" || *secret == "" {
		panic("-db and -secret required")
	}
	db, err := store.Open(config.Database{Driver: "sqlite", DSN: *path + "?_pragma=busy_timeout(15000)", MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		panic(err)
	}
	defer db.Close()
	users := auth.NewRepository(db.DB, 4, 8)
	signer, err := auth.NewSigner(*secret, time.Hour, time.Hour)
	if err != nil {
		panic(err)
	}
	out := []map[string]any{}
	if *adminEmail != "" {
		user, err := users.FindByEmail(context.Background(), *adminEmail)
		if err != nil {
			panic(err)
		}
		if user.Role != auth.RoleSuperAdmin {
			panic("test administrator not found")
		}
		token, _, err := signer.SignUser(user.ID, user.Username, user.PublicNickname(), user.AvatarURL, user.Role, user.IsDeveloper)
		if err != nil {
			panic(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode([]map[string]any{{"id": user.ID, "username": user.Username, "nickname": user.PublicNickname(), "token": token}}); err != nil {
			panic(err)
		}
		return
	}
	for i, n := range []string{"Alpha", "Bravo", "Charlie"} {
		username := fmt.Sprintf("social_%d_%d", time.Now().UnixMilli(), i)
		u, err := users.RegisterWithPassword(context.Background(), username+"@test.invalid", username, "test-password-2026", n)
		if err != nil {
			panic(err)
		}
		token, _, err := signer.SignUser(u.ID, u.Username, u.PublicNickname(), u.AvatarURL, u.Role, u.IsDeveloper)
		if err != nil {
			panic(err)
		}
		out = append(out, map[string]any{"id": u.ID, "username": u.Username, "nickname": n, "token": token})
	}
	if err = json.NewEncoder(os.Stdout).Encode(out); err != nil {
		panic(err)
	}
}
