package application

import (
	"context"
	"errors"
	"testing"
)

func TestServerMutationDisconnectsOnlyAfterPersistence(t *testing.T) {
	for _, action := range []string{"disable", "delete", "token"} {
		for _, fail := range []bool{false, true} {
			t.Run(action+map[bool]string{true: "-failure", false: "-success"}[fail], func(t *testing.T) {
				repo := newRecordRepositoryFake()
				repo.items["s"] = Record{ID: "s", Kind: "servers", Name: "server", Detail: `{"token":"old"}`, Enabled: true}
				runtime := &bridgeRuntimeFake{}
				service := NewRecords(repo, runtime)
				ctx := context.Background()
				if fail {
					repo.saveErr = errors.New("disk failed")
					repo.deleteErr = repo.saveErr
				}
				repo.beforeSave = func(Record) {
					if len(runtime.disconnected) != 0 {
						t.Fatal("disconnected before save")
					}
				}
				var err error
				if action == "delete" {
					err = service.Delete(ctx, "servers", "s")
				} else {
					item := repo.items["s"]
					if action == "disable" {
						item.Enabled = false
					} else {
						item.Detail = `{"token":"new"}`
					}
					_, err = service.Update(ctx, item)
				}
				if fail {
					if err == nil || len(runtime.disconnected) != 0 {
						t.Fatal("failed mutation revoked connection", err)
					}
				} else if err != nil || len(runtime.disconnected) != 1 {
					t.Fatal("persisted revocation did not close connection", runtime.disconnected, err)
				}
			})
		}
	}
}

func TestManagedDeleteRequiresDedicatedEndpoint(t *testing.T) {
	repo := newRecordRepositoryFake()
	repo.items["s"] = Record{ID: "s", Kind: "servers", Name: "world", Detail: "{\"mode\":\"managed\",\"directory\":\"world\"}"}
	service := NewRecords(repo)
	ctx := context.Background()
	if _, err := service.Update(ctx, Record{ID: "s", Kind: "servers", Name: "world", Detail: "{}"}); err == nil {
		t.Fatal("managed mode removed through generic update")
	}
	if err := service.Delete(ctx, "servers", "s"); err == nil || repo.deletes != 0 {
		t.Fatalf("managed server deleted outside manager: %v", err)
	}
}
