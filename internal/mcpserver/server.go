// SPDX-License-Identifier: MPL-2.0

// Package mcpserver exposes the archive and the WhatsApp client as MCP tools.
package mcpserver

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mau.fi/whatsmeow/types"

	"github.com/StephanMeijer/whatsapp-mcp/internal/store"
	"github.com/StephanMeijer/whatsapp-mcp/internal/wa"
)

// WhatsApp is the part of *wa.Client the tools use.
type WhatsApp interface {
	Status() wa.Status
	Contacts(ctx context.Context, query string) ([]wa.Contact, error)
	// CheckNumbers reports which of the phone numbers ("+" and digits, from
	// wa.NormalizePhone) are on WhatsApp, one entry per number in order.
	CheckNumbers(ctx context.Context, phones []string) ([]wa.NumberCheck, error)
	// GroupInfo returns a group's description, settings and members.
	GroupInfo(ctx context.Context, group types.JID) (wa.Group, error)
	// ContactInfo returns a person's profile: about text, business name, picture.
	ContactInfo(ctx context.Context, jid types.JID) (wa.ContactInfo, error)
	// ProfilePicture downloads a contact's or group's picture; wa.ErrPictureHidden
	// or wa.ErrNoPicture when there is none to show.
	ProfilePicture(ctx context.Context, jid types.JID, preview bool) (wa.Media, error)
	// SendText sends a message, as a reply quoting quoted when it is set.
	SendText(ctx context.Context, recipient, text string, quoted *store.Message) (store.Message, error)
	// Forward sends an archived message to recipient labelled "Forwarded".
	Forward(ctx context.Context, recipient string, m store.Message) (store.Message, error)
	// SendPoll sends a poll; with multiple, people may choose several options.
	SendPoll(ctx context.Context, recipient, question string, options []string, multiple bool) (store.Message, error)
	// CreateGroup makes a group and tries to add members; it fails only when
	// no group was made, and reports each member's outcome otherwise.
	CreateGroup(ctx context.Context, name string, members []types.JID) (wa.GroupCreated, error)
	// LeaveGroup leaves a group.
	LeaveGroup(ctx context.Context, group types.JID) error
	// UpdateGroupMembers adds, removes, promotes or demotes people in a group
	// and reports each one's outcome.
	UpdateGroupMembers(ctx context.Context, group types.JID, action string, members []types.JID) ([]wa.MemberResult, error)
	// SetGroupInfo renames a group and/or changes its description, and
	// reports which parts were applied, also on an error.
	SetGroupInfo(ctx context.Context, group types.JID, name, description *string) (wa.GroupInfoApplied, error)
	// GroupInviteLink returns a group's invite link; reset makes a new one
	// and revokes the old.
	GroupInviteLink(ctx context.Context, group types.JID, reset bool) (string, error)
	// PostStatus posts a text status update to the account's status audience.
	PostStatus(ctx context.Context, text string) (store.Message, error)
	// React sets the account's reaction to a message; "" removes it.
	React(ctx context.Context, chat types.JID, target store.Message, emoji string) error
	// DeleteMessage deletes one of the account's own messages for everyone.
	DeleteMessage(ctx context.Context, chat types.JID, target store.Message) error
	// EditMessage changes the text or caption of one of the account's own
	// messages and returns it as edited.
	EditMessage(ctx context.Context, chat types.JID, target store.Message, text string) (store.Message, error)
	// SetChatState archives, pins or mutes a chat on WhatsApp, for each field
	// that is set; recording it in the archive is the caller's job.
	SetChatState(ctx context.Context, chat types.JID, f store.ChatFlags) error
	// SetDisappearingTimer turns disappearing messages on for a chat with the
	// given timer, or off with 0; recording it in the archive is the caller's job.
	SetDisappearingTimer(ctx context.Context, chat types.JID, timer time.Duration) error
	// MarkChatRead marks a chat as read on all the account's devices.
	MarkChatRead(ctx context.Context, chat types.JID) error
	// Canonical maps a JID to the form the archive uses: the phone-number
	// JID for an @lid whose number is known, without a device part.
	Canonical(ctx context.Context, jid types.JID) types.JID
	// Names returns display names for the JIDs it knows; others are absent.
	Names(ctx context.Context, jids []types.JID) (map[types.JID]string, error)
	// Media downloads an archived media message's file.
	Media(ctx context.Context, m store.Message) (wa.Media, error)
	// SendMedia uploads and sends a file.
	SendMedia(ctx context.Context, recipient string, f wa.OutgoingMedia) (store.Message, error)
	// SendLocation sends a location pin.
	SendLocation(ctx context.Context, recipient string, lat, lon float64, name, address string) (store.Message, error)
	// SendContact sends a contact card.
	SendContact(ctx context.Context, recipient, name, phone string) (store.Message, error)
	// RejectCall declines a call that is still ringing.
	RejectCall(ctx context.Context, callID string) (store.Call, error)
	// FetchOlder asks the phone for messages older than the archive has.
	FetchOlder(ctx context.Context, chatJID string, count int, wait time.Duration) (wa.FetchResult, error)
}

// New returns an MCP server with the tools opts allows. It fails if an
// allowed recipient is not a valid JID or phone number.
func New(version string, whatsapp WhatsApp, st *store.Store, opts Options) (*mcp.Server, error) {
	pol, err := newPolicy(opts)
	if err != nil {
		return nil, err
	}
	// The folder stays open for the life of the process; os.Root confines
	// every lookup to it, so paths cannot escape via "..", absolute paths or
	// symlinks.
	var mediaRoot *os.Root
	if opts.MediaDir != "" {
		if mediaRoot, err = os.OpenRoot(opts.MediaDir); err != nil {
			return nil, fmt.Errorf("media dir: %w", err)
		}
	}
	instructions := "Read, search and send WhatsApp messages for the paired account. " +
		"Only messages received while this server ran (plus the initial history sync) are available. " +
		"Use list_chats or search_contacts to find a JID before calling list_messages or send_message. " +
		"To message a number that has no chat yet, look it up with check_number first."
	switch {
	case pol.readOnly:
		instructions = "Read and search WhatsApp messages for the paired account. This server is read-only: " +
			"it cannot send messages. Only messages received while this server ran (plus the initial history sync) " +
			"are available. Use list_chats or search_contacts to find a JID before calling list_messages."
	case pol.allowed != nil:
		instructions += " Sending is limited to an allowlist of recipients; other recipients are refused."
	}

	s := mcp.NewServer(&mcp.Implementation{Name: "whatsapp-mcp", Version: version}, &mcp.ServerOptions{
		Instructions: instructions,
	})
	registerTools(s, &tools{wa: whatsapp, store: st, policy: pol, mediaRoot: mediaRoot})
	return s, nil
}

// maxRequestBody fits the largest file send_media accepts once
// base64-encoded, plus room for the rest of the request. The SDK's default
// of 4 MiB would cap files at about 3 MB.
var maxRequestBody = int64(base64.StdEncoding.EncodedLen(wa.MaxMediaBytes)) + 1<<20

// HandlerOptions configures Handler.
type HandlerOptions struct {
	// HostCheckedByCaller turns off the SDK's DNS-rebinding check, which
	// refuses any non-loopback Host on a loopback listener and so also a
	// reverse proxy that keeps the public Host. Set it only when the caller
	// checks Host itself (see httpx.AllowHosts).
	HostCheckedByCaller bool
}

// Handler serves s over streamable HTTP.
func Handler(s *mcp.Server, opts HandlerOptions) http.Handler {
	server := func(*http.Request) *mcp.Server { return s }
	legacyOptions := mcp.StreamableHTTPOptions{
		MaxRequestBodyBytes:        maxRequestBody,
		DisableLocalhostProtection: opts.HostCheckedByCaller,
	}
	legacy := mcp.NewStreamableHTTPHandler(server, &legacyOptions)
	modernOptions := legacyOptions
	modernOptions.Stateless = true
	modern := mcp.NewStreamableHTTPHandler(server, &modernOptions)

	// MCP 2026-07-28 uses stateless requests. Keep existing HTTP sessions
	// and the legacy initialization handshake on the stateful handler.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost &&
			r.Header.Get("Mcp-Protocol-Version") >= "2026-07-28" &&
			r.Header.Get("Mcp-Session-Id") == "" &&
			r.Header.Get("Mcp-Method") != "initialize" {
			modern.ServeHTTP(w, r)
			return
		}
		legacy.ServeHTTP(w, r)
	})
}
