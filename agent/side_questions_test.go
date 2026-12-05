package agent

import (
	"context"
	"encoding/json"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/sidequestion"
)

type sideAgentProvider struct {
	calls int
	path  string
}

func (p *sideAgentProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(y func(llm.StreamEvent, error) bool) {
		msg, stop, _, err := p.Complete(ctx, req)
		if err != nil {
			y(llm.StreamEvent{}, err)
			return
		}
		for _, b := range msg.Content {
			if b.Type == llm.BlockToolUse {
				if !y(llm.StreamEvent{Type: llm.SEToolUseStart, ToolID: b.ID, ToolName: b.Name}, nil) {
					return
				}
				if !y(llm.StreamEvent{Type: llm.SEToolInputJSON, Text: string(b.Input)}, nil) {
					return
				}
			} else if !y(llm.StreamEvent{Type: llm.SETextDelta, Text: b.Text}, nil) {
				return
			}
		}
		if !y(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: stop}, nil) {
			return
		}
		y(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}
func (p *sideAgentProvider) Complete(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.calls++
	if p.calls == 1 {
		input, _ := json.Marshal(map[string]string{"file_path": p.path})
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "fixture-read", Name: "Read", Input: input}}}, "tool_use", llm.Usage{}, nil
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("main finished")}}, "end_turn", llm.Usage{}, nil
}

func TestSideActualChatCheckpointToolResultAndTranscriptIsolation(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(map[bool]string{true: "stream", false: "atomic"}[streaming], func(t *testing.T) {
			dir := t.TempDir()
			// Inside the chat's session working directory: the file tools reach nothing else.
			file := filepath.Join(dir, "sessions", "conv-987654", "asset.txt")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("controlled-homepage-result"), 0600); err != nil {
				t.Fatal(err)
			}
			p := &sideAgentProvider{path: file}
			bound := sidequestion.Bind(p, sidequestion.Model{Model: "fixture", Streaming: streaming})
			store := transcript.NewStore(filepath.Join(dir, "transcripts"))
			chat := NewChatAgent(bound, "fixture", dir, store, 100000)
			chat.SetNonStreaming(func() bool { return !streaming })
			var snapshots []sidequestion.Snapshot
			var activities []db.Activity
			ctx := sidequestion.WithPublisher(t.Context(), func(s sidequestion.Snapshot) { snapshots = append(snapshots, s) })
			// Linked/expert conversations retain task attribution in their context.
			// Their checkpoint parent must still match the conversation-only DB lane.
			identity := RunInfo{TaskID: 123, ExplorationID: 456, IntentID: 789}
			ctx = WithRunInfo(ctx, identity)
			if _, err := chat.Chat(ctx, "mainagent", "conv-987654", "Read the local fixture", 5, time.Minute, false, func(a db.Activity) { activities = append(activities, a) }); err != nil {
				t.Fatal(err)
			}
			if len(snapshots) < 3 {
				t.Fatalf("actual Chat missed capture hooks: %d", len(snapshots))
			}
			for _, snapshot := range snapshots {
				if snapshot.Parent != (sidequestion.Parent{ConversationID: 987654}) {
					t.Fatalf("conversation checkpoint inherited task-run parent: %+v", snapshot.Parent)
				}
			}
			if got := RunInfoFrom(ctx); got != identity {
				t.Fatalf("checkpoint capture changed task attribution: %+v", got)
			}
			last := snapshots[len(snapshots)-1]
			raw, _ := json.Marshal(last)
			if last.Parent.ConversationID != 987654 || !strings.Contains(string(raw), "controlled-homepage-result") || !strings.Contains(string(raw), "main finished") {
				t.Fatalf("missing real tool result/final reply: %s", raw)
			}
			before, err := os.ReadFile(store.MainPath("conv-987654"))
			if err != nil {
				t.Fatal(err)
			}
			count := len(activities)
			tools := 0
			for _, a := range activities {
				if a.Kind == "tool_use" {
					tools++
				}
			}
			if tools != 1 {
				t.Fatalf("main fixture tool executions: %d", tools)
			}
			req, err := sidequestion.BuildRequest(last, nil, "side-only-question")
			if err != nil {
				t.Fatal(err)
			}
			// Reset the fake to request another Read; the side executor cannot run it.
			p.calls = 0
			p.path = filepath.Join(dir, "nonexistent")
			answer, err := (sidequestion.SideQuestionService{Provider: bound}).Answer(t.Context(), req, streaming, nil)
			if err != nil || !answer.ToolUse || p.calls != 1 || !strings.Contains(answer.Text, "cannot execute tool") {
				t.Fatalf("tool denial %+v %v", answer, err)
			}
			after, err := os.ReadFile(store.MainPath("conv-987654"))
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) || len(activities) != count {
				t.Fatal("side question modified main transcript/activity")
			}
			if len(snapshots) == 0 || snapshots[len(snapshots)-1].Version != last.Version {
				t.Fatal("side request replaced main checkpoint")
			}
		})
	}
}

func TestSideCaptureParentLanes(t *testing.T) {
	for _, tc := range []struct {
		name string
		info RunInfo
		want sidequestion.Parent
	}{
		{name: "conversation", info: RunInfo{SessionID: "conv-19"}, want: sidequestion.Parent{ConversationID: 19}},
		{name: "task_linked_conversation", info: RunInfo{SessionID: "conv-19", TaskID: 23, ExplorationID: 29, IntentID: 31}, want: sidequestion.Parent{ConversationID: 19}},
		{name: "task_main", info: RunInfo{TaskID: 23, ExplorationID: 29}, want: sidequestion.Parent{TaskID: 23, ExplorationID: 29}},
		{name: "task_worker", info: RunInfo{TaskID: 23, ExplorationID: 29, IntentID: 31}, want: sidequestion.Parent{TaskID: 23, ExplorationID: 29, IntentID: 31}},
	} {
		for _, streaming := range []bool{false, true} {
			t.Run(tc.name+"/"+map[bool]string{true: "stream", false: "atomic"}[streaming], func(t *testing.T) {
				provider := sidequestion.Bind(&sideAgentProvider{}, sidequestion.Model{Model: "parent-fixture", Streaming: streaming})
				var snapshots []sidequestion.Snapshot
				ctx := sidequestion.WithPublisher(t.Context(), func(s sidequestion.Snapshot) { snapshots = append(snapshots, s) })
				ctx = WithRunInfo(ctx, tc.info)
				opts := agentcore.Options{Provider: provider}
				ctx = attachSideCapture(ctx, &opts)
				request := llm.CompletionRequest{Messages: []llm.Message{llm.UserText("synthetic checkpoint")}}
				if streaming {
					for _, err := range opts.Deps.CallModel(ctx, request) {
						if err != nil {
							t.Fatal(err)
						}
					}
				} else if _, _, _, err := opts.Deps.CallModelSync(ctx, request); err != nil {
					t.Fatal(err)
				}
				if len(snapshots) < 2 {
					t.Fatalf("missing provider checkpoint: %d", len(snapshots))
				}
				for _, snapshot := range snapshots {
					if snapshot.Parent != tc.want || snapshot.Parent.Key() != tc.want.Key() {
						t.Fatalf("checkpoint parent %+v; want %+v", snapshot.Parent, tc.want)
					}
				}
				if got := RunInfoFrom(ctx); got != tc.info {
					t.Fatalf("capture changed tool attribution: %+v; want %+v", got, tc.info)
				}
			})
		}
	}
}
