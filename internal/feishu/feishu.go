// Package feishu sends group messages and receives card callbacks over the long connection.
package feishu

import (
	"context"
	"encoding/json"
	"fmt"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"

	"dev_orchestrator/internal/config"
)

// Action is a card button click, reduced to what the workflow needs.
type Action struct {
	EventID   string
	OpenID    string
	Value     json.RawMessage
	FormValue map[string]any
}

// Reply is the callback response: a toast and optionally a replacement card.
type Reply struct {
	ToastType string // info | warning | error
	Toast     string
	Card      map[string]any
}

// Client wraps the Feishu SDK.
type Client struct {
	cfg config.Feishu
	api *lark.Client
}

// New builds a client; opts let tests point the SDK at a stub server.
func New(cfg config.Feishu, opts ...lark.ClientOptionFunc) *Client {
	return &Client{cfg: cfg, api: lark.NewClient(cfg.AppID, cfg.AppSecret, opts...)}
}

// Send posts a message to the configured chat; uuid makes Feishu drop duplicates.
func (c *Client) Send(ctx context.Context, msgType, content, uuid string) error {
	req := larkim.NewCreateMessageReqBuilder().ReceiveIdType("chat_id").
		Body(larkim.NewCreateMessageReqBodyBuilder().ReceiveId(c.cfg.ChatID).MsgType(msgType).Content(content).Uuid(uuid).Build()).
		Build()
	resp, err := c.api.Im.V1.Message.Create(ctx, req)
	if err != nil {
		return fmt.Errorf("feishu send: %w", err)
	}
	if !resp.Success() {
		return fmt.Errorf("feishu send: code %d: %s", resp.Code, resp.Msg)
	}
	return nil
}

// Listen blocks on the long connection and passes every card action to handle.
func (c *Client) Listen(ctx context.Context, handle func(context.Context, Action) Reply) error {
	d := dispatcher.NewEventDispatcher("", "").OnP2CardActionTrigger(
		func(ctx context.Context, ev *callback.CardActionTriggerEvent) (*callback.CardActionTriggerResponse, error) {
			return toResponse(handle(ctx, toAction(ev))), nil
		})
	ws := larkws.NewClient(c.cfg.AppID, c.cfg.AppSecret, larkws.WithEventHandler(d), larkws.WithLogLevel(larkcore.LogLevelWarn))
	return ws.Start(ctx)
}

func toAction(ev *callback.CardActionTriggerEvent) Action {
	var a Action
	if ev.EventV2Base != nil && ev.EventV2Base.Header != nil {
		a.EventID = ev.EventV2Base.Header.EventID
	}
	if ev.Event == nil {
		return a
	}
	if ev.Event.Operator != nil {
		a.OpenID = ev.Event.Operator.OpenID
	}
	if ev.Event.Action != nil {
		a.Value, _ = json.Marshal(ev.Event.Action.Value)
		a.FormValue = ev.Event.Action.FormValue
	}
	return a
}

func toResponse(r Reply) *callback.CardActionTriggerResponse {
	resp := &callback.CardActionTriggerResponse{}
	if r.Toast != "" {
		resp.Toast = &callback.Toast{Type: r.ToastType, Content: r.Toast}
	}
	if r.Card != nil {
		resp.Card = &callback.Card{Type: "raw", Data: r.Card}
	}
	return resp
}
