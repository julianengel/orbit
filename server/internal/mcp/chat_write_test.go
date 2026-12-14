package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

func TestSendChatMessage(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		store := chat.NewStore(f.database)
		member := testdb.User(t, f.database, "member@example.com")
		testdb.Member(t, f.database, f.workspaceID, member, "member")
		channel := func(workspace id.ID, name string, kind chat.ConversationKind, members ...id.ID) id.ID {
			t.Helper()
			c, err := store.CreateChannel(ctx, workspace, f.ownerID, chat.ChannelCreate{Name: name, Kind: kind, MemberIDs: members})
			if err != nil {
				t.Fatal(err)
			}
			return c.Value.ID
		}
		joined := channel(f.workspaceID, "joined", chat.KindPrivate, member)
		tools := mcp.NewTools(mcp.NewCalls(tokenapi.New(f.database, origin)))
		p := &apitokens.Principal{WorkspaceID: f.workspaceID, CreatorID: member, ActorID: member, Scopes: []apitokens.Scope{apitokens.ChatRead}}
		principals := []*apitokens.Principal{p}
		const name = "send_chat_message"
		listed := func() bool {
			for _, tool := range tools.ListTools(principals) {
				if strings.Contains(string(tool), name) {
					return true
				}
			}
			return false
		}
		if listed() {
			t.Fatal("read grant lists send")
		}
		if _, err := tools.CallTool(ctx, principals, name, nil); err == nil || !strings.Contains(err.Message, "permission") {
			t.Fatalf("read grant: %v", err)
		}
		if len(apitokens.ParseScopeList("chat:write")) != 0 {
			t.Fatal("API tokens gained chat writes")
		}
		p.Scopes = []apitokens.Scope{apitokens.ChatWrite}
		if !listed() || !p.Allows(apitokens.ChatRead) {
			t.Fatal("write grant lacks chat tools")
		}
		send := func(conversation id.ID, root *id.ID, body string, allowed bool) chat.MessageRecord {
			t.Helper()
			args := map[string]json.RawMessage{}
			for k, v := range map[string]any{"conversation_id": conversation, "thread_root_id": root, "body": body} {
				args[k], _ = json.Marshal(v)
			}
			raw, rpcErr := tools.CallTool(ctx, principals, name, args)
			var result struct {
				IsError bool               `json:"isError"`
				Message chat.MessageRecord `json:"structuredContent"`
			}
			if rpcErr != nil || json.Unmarshal(raw, &result) != nil || result.IsError == allowed {
				t.Fatalf("send allowed=%t: %s %v", allowed, raw, rpcErr)
			}
			return result.Message
		}
		post := send(joined, nil, "**Hello** <!channel> <!here>", true)
		if post.AuthorID != member || post.Body != "Sent via MCP\n\n**Hello** @channel @here" || post.Mentions.Channel || post.Mentions.Here {
			t.Fatalf("post: %+v", post)
		}
		reply := send(joined, &post.ID, "reply", true)
		if reply.ThreadRootID == nil || *reply.ThreadRootID != post.ID {
			t.Fatalf("reply: %+v", reply)
		}
		send(joined, &reply.ID, "nested", false)
		send(joined, nil, "  ", false)
		send(channel(f.workspaceID, "other", chat.KindPublic, member), &post.ID, "wrong root", false)
		left := channel(f.workspaceID, "former", chat.KindPrivate, member)
		if _, err := store.LeaveChannel(ctx, f.workspaceID, member, left); err != nil {
			t.Fatal(err)
		}
		send(left, nil, "no longer joined", false)
		send(channel(f.workspaceID, "secret", chat.KindPrivate), nil, "not invited", false)
		other := testdb.Workspace(t, f.database, f.ownerID, "Other")
		testdb.Member(t, f.database, other, member, "member")
		send(channel(other, "outside", chat.KindPublic, member), nil, "wrong workspace", false)
		dm, err := store.OpenDm(ctx, f.workspaceID, member, []id.ID{f.ownerID})
		if err != nil {
			t.Fatal(err)
		}
		send(dm.Value.ID, nil, "direct", false)
		if _, err := store.ArchiveChannel(ctx, f.workspaceID, f.ownerID, joined); err != nil {
			t.Fatal(err)
		}
		send(joined, nil, "archived", false)
	})
}
