package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

func (s *server) getNotifications(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.NotificationSettings(r.Context())
	reply(w, http.StatusOK, v, err)
}

func (s *server) putNotifications(w http.ResponseWriter, r *http.Request) {
	var in service.NotificationUpdate
	if !decode(w, r, &in) {
		return
	}
	v, err := s.svc.UpdateNotificationSettings(r.Context(), in)
	reply(w, http.StatusOK, v, err)
}

func (s *server) testNotification(w http.ResponseWriter, r *http.Request) {
	var in service.NotificationTestRequest
	if !decode(w, r, &in) {
		return
	}
	err := s.svc.TestNotificationChannel(r.Context(), in)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, NotificationTestReply{OK: true})
	case errors.Is(err, context.Canceled):
		// client went away; nothing to write
	case errors.Is(err, service.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err)
	default:
		writeErr(w, http.StatusBadGateway, err)
	}
}
