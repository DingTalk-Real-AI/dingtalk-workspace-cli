package source

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	streamevent "github.com/open-dingtalk/dingtalk-stream-sdk-go/event"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/payload"
)

func TestCrossPlatformCoveragePersonalBusinessEventID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers payload.DataFrameHeader
		data    string
		want    string
	}{
		{"explicit header", payload.DataFrameHeader{streamevent.DataFrameHeaderKEventId: "header-event"}, `{"eventId":"body-event"}`, "header-event"},
		{"header alias", payload.DataFrameHeader{"EVENT_ID": "alias-event"}, `{"eventId":"body-event"}`, "alias-event"},
		{"Notable body", nil, `{"eventId":"body-event","payload":{"body":{"baseId":"publicBase","body":{"fieldValues":{"cleared":null}}}}}`, "body-event"},
		{"body alias", nil, `{"event_id":"body-event"}`, "body-event"},
		{"legacy frame", nil, `{}`, "transport-frame"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := payload.DataFrameHeader{payload.DataFrameHeaderKMessageId: "transport-frame"}
			for key, value := range tc.headers {
				headers[key] = value
			}
			raw := personalSourceForRawEventTests().rawEventFromDataFrame(&payload.DataFrame{Headers: headers, Data: tc.data})
			if raw.EventID != tc.want || raw.Data != tc.data {
				t.Fatalf("business identity or original payload changed: %#v", raw)
			}
		})
	}
}

func TestCrossPlatformCoverageEventCorePersonalSupersededRetry(t *testing.T) {
	source, err := NewPersonal(PersonalConfig{
		AccessToken: "stale",
		ForceRefreshToken: func(context.Context, string) (string, error) {
			return "rotated", nil
		},
		ClassifyRetryReject: func(token string) (bool, error) {
			if token != "rotated" {
				t.Fatalf("classified token = %q", token)
			}
			return true, nil
		},
		ClientID:  "client",
		SourceID:  "source",
		TicketURL: "https://ticket.test",
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Body:       io.NopCloser(strings.NewReader("rejected")),
				Header:     make(http.Header),
			}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.fetchTicket(context.Background()); !isRetryablePersonalError(err) {
		t.Fatalf("superseded retry error = %v", err)
	}
}
