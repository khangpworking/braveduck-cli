package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// cmdGmail: `gmail connect|status|disconnect`. Connecting is the OAuth
// Desktop loopback flow on the owner's own computer; braveduck stores
// only a sealed refresh token and still never sends email (R-DOC05) —
// there is no `gmail send`, here or anywhere.
func cmdGmail(ctx context.Context, svc *service.Service, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: braveduck gmail connect|status|disconnect")
	}
	switch args[0] {
	case "connect":
		fmt.Println("Opening Google's consent page in your browser…")
		fmt.Println("If it doesn't open, copy the URL printed below into your browser.")
		st, err := svc.ConnectGmail(ctx, func(url string) error {
			fmt.Println(url)
			openBrowser(url)
			return nil
		}, 0)
		if err != nil {
			return err
		}
		fmt.Printf("Gmail connected (scope %s, since %s). braveduck still never sends email — drafts go from your own mail app.\n",
			st.Scope, st.ConnectedAt)
		return nil
	case "status":
		st, err := svc.GmailStatus(ctx)
		if err != nil {
			return err
		}
		switch {
		case st.Connected:
			fmt.Printf("Gmail connected (scope %s, since %s)\n", st.Scope, st.ConnectedAt)
		case st.NeedsReconnect:
			fmt.Println("Gmail connection unreadable — run `braveduck gmail connect` again")
		case !st.Configured:
			fmt.Printf("Gmail not configured — set %s and %s (docs/gmail-connect.md)\n",
				service.GmailClientIDEnv, service.GmailClientSecretEnv)
		default:
			fmt.Println("Gmail not connected — run `braveduck gmail connect`")
		}
		return nil
	case "disconnect":
		existed, revoked, err := svc.DisconnectGmail(ctx)
		if err != nil {
			return err
		}
		if !existed {
			fmt.Println("Gmail was not connected")
			return nil
		}
		if revoked {
			fmt.Println("Gmail disconnected and the token revoked at Google")
		} else {
			fmt.Println("Gmail disconnected (local token deleted; Google revoke not confirmed)")
		}
		return nil
	default:
		return fmt.Errorf("unknown gmail command %q (connect|status|disconnect)", args[0])
	}
}
