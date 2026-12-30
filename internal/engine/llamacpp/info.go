package llamacpp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"
)

// Info is what a running server says about the model it really loaded. -1: not readable.
type Info struct {
	Ctx         int // tokens of context of one slot; --fit can have lowered the context that was asked
	CtxTrain    int // context the model was trained on
	CardLayers  int // layers asked of the cards, "offloaded X/Y": a processor build prints it too, Placed tells where the weights are
	TotalLayers int // layers there are, the output layer included
}

// logHead is how much of the log is read: the placement of the weights is written at the start.
const logHead = 8 << 20

// Log returns the beginning of the log of the server, "" when it is not readable.
func (s *Server) Log() string {
	if s == nil || s.LogPath == "" {
		return ""
	}
	f, err := os.Open(s.LogPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, logHead))
	return string(b)
}

// Info reads the context from /v1/models (then /props) and the layers from the log.
func (s *Server) Info(ctx context.Context) Info {
	info := Info{Ctx: -1, CtxTrain: -1, CardLayers: -1, TotalLayers: -1}
	client := &http.Client{Timeout: 5 * time.Second}
	var models struct {
		Data []struct {
			Meta struct {
				Ctx      *int `json:"n_ctx"`
				CtxTrain *int `json:"n_ctx_train"`
			} `json:"meta"`
		} `json:"data"`
	}
	if getJSON(ctx, client, s.BaseURL+"/v1/models", &models) && len(models.Data) > 0 {
		if v := models.Data[0].Meta.Ctx; v != nil && *v > 0 {
			info.Ctx = *v
		}
		if v := models.Data[0].Meta.CtxTrain; v != nil && *v > 0 {
			info.CtxTrain = *v
		}
	}
	if info.Ctx < 0 {
		var props struct {
			Default struct {
				Ctx *int `json:"n_ctx"`
			} `json:"default_generation_settings"`
		}
		if getJSON(ctx, client, s.BaseURL+"/props", &props) && props.Default.Ctx != nil && *props.Default.Ctx > 0 {
			info.Ctx = *props.Default.Ctx
		}
	}
	if n, total, ok := Offloaded(s.Log()); ok {
		info.CardLayers, info.TotalLayers = n, total
	}
	return info
}

func getJSON(ctx context.Context, client *http.Client, url string, into any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(into) == nil
}
