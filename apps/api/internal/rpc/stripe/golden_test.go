// ports: none, new in the Go backend. The vectors are what stripe-node, which the TypeScript backend called Stripe with, says; they were generated from stripe-node 23.1.0 at commit bf979588, by testdata/gen.mjs, which lives in that commit only.
package stripe_test

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	stripego "github.com/stripe/stripe-go/v87"

	"github.com/DataScience-GT/query/apps/api/internal/metrics"
	rpcstripe "github.com/DataScience-GT/query/apps/api/internal/rpc/stripe"
)

type recordedRequest struct {
	Name, Method, Path, Version string
	Form                        [][2]string
}

func loadRequests(t *testing.T) []recordedRequest {
	t.Helper()
	raw, err := os.ReadFile("testdata/stripe-requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []recordedRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

type vectors struct {
	Secret    string
	Timestamp int64
	Signed    []struct {
		Name, Payload, Header, Secret string
		Valid                         bool
	}
	Aged []struct {
		Age     int64
		Payload string
		Secret  string
		Valid   bool
	}
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/webhook-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func metricsCounter(plan, bootcamp, addOnOnly string) prometheus.Counter {
	return metrics.PaymentIntents.WithLabelValues(plan, bootcamp, addOnOnly)
}

// The signature check agrees with stripe-node on every vector it was generated from:
// a signed event, rolled secrets, a v0-only header, a changed body, another secret and
// a header that is not one.
func TestWebhookSignatureAgreesWithStripeNode(t *testing.T) {
	t.Parallel()
	v := loadVectors(t)
	for _, c := range v.Signed {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			_, err := rpcstripe.Verified([]byte(c.Payload), c.Header, c.Secret, stripego.WithIgnoreTolerance())
			if (err == nil) != c.Valid {
				t.Errorf("err = %v, stripe-node says valid = %v", err, c.Valid)
			}
		})
	}
}

// The HMAC itself is the one stripe-node computed: "<timestamp>.<body>" under the
// secret, in hex.
func TestWebhookSignatureIsTheHMACStripeNodeComputed(t *testing.T) {
	t.Parallel()
	v := loadVectors(t)
	c := v.Signed[0]
	sum := hex.EncodeToString(stripego.ComputeSignature(time.Unix(v.Timestamp, 0), []byte(c.Payload), c.Secret))
	if want := fmt.Sprintf("t=%d,v1=%s", v.Timestamp, sum); c.Header != want {
		t.Errorf("header = %q, want %q", c.Header, want)
	}
}

// A signature older than five minutes is refused, one made now or a minute ago is
// not, and one that claims to be from the future is not either: stripe-node checks
// only the past, and so does the Go check.
func TestWebhookSignatureAgeAgreesWithStripeNode(t *testing.T) {
	t.Parallel()
	v := loadVectors(t)
	for _, c := range v.Aged {
		t.Run(fmt.Sprintf("signed %ds ago", c.Age), func(t *testing.T) {
			t.Parallel()
			// Headers carry whole seconds, so time.Now() minus the age would be
			// rounded down, up to a second older than the vector says: 299s then
			// failed as over 300. Start from the next whole second instead, so the
			// age checked is just under c.Age and 301s is still over.
			at := time.Unix(time.Now().Unix()+1-c.Age, 0)
			header := fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(stripego.ComputeSignature(at, []byte(c.Payload), c.Secret)))
			_, err := rpcstripe.Verified([]byte(c.Payload), header, c.Secret)
			if (err == nil) != c.Valid {
				t.Errorf("err = %v, stripe-node says valid = %v", err, c.Valid)
			}
		})
	}
}

func TestEveryVectorIsHeldToSomething(t *testing.T) {
	t.Parallel()
	v := loadVectors(t)
	valid, invalid := 0, 0
	for _, c := range v.Signed {
		if c.Valid {
			valid++
		} else {
			invalid++
		}
	}
	if valid < 3 || invalid < 6 || len(v.Aged) < 4 || !strings.HasPrefix(v.Secret, "whsec_") {
		t.Errorf("%d valid, %d invalid, %d aged", valid, invalid, len(v.Aged))
	}
}
