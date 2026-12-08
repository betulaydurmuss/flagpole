// Command checkout is a small web handler that asks flagpole which
// checkout to show. Start the demo with `flagpole serve -demo`, copy the
// prod SDK key it prints, then:
//
//	FLAGPOLE_SDK_KEY=sdk-prod-... go run ./examples/checkout
//	curl 'http://127.0.0.1:8090/checkout?user=u-1042&plan=pro'
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/betulaydurmuss/flagpole/client"
)

func main() {
	ctx := context.Background()
	flags, err := client.New(ctx, envOr("FLAGPOLE_URL", "http://127.0.0.1:8753"), os.Getenv("FLAGPOLE_SDK_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	defer flags.Close()

	http.HandleFunc("/checkout", func(w http.ResponseWriter, r *http.Request) {
		user := client.User{Key: r.URL.Query().Get("user"), Attrs: map[string]any{"plan": r.URL.Query().Get("plan")}}
		if user.Key == "" {
			http.Error(w, "?user= is needed", http.StatusBadRequest)
			return
		}
		page := "three-step checkout"
		if flags.Bool("new-checkout", user, false) {
			page = "one-page checkout"
		}
		limit := flags.Number("max-upload-mb", user, 10)
		fmt.Fprintf(w, "%s for %s, uploads up to %.0f MB\n", page, user.Key, limit)
	})
	srv := &http.Server{Addr: "127.0.0.1:8090", ReadHeaderTimeout: 5 * time.Second}
	log.Println("listening on http://127.0.0.1:8090/checkout?user=u-1042")
	if err := srv.ListenAndServe(); err != nil {
		log.Println(err)
	}
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
