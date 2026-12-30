// Fake llama-server for the tests. --mode ok listens and answers /health, /v1/models, /props and /completion; --mode crash
// writes 60 lines and exits with an error; --mode mute exits with an error without writing; --mode deaf runs without
// listening. The environment shapes the rest:
//
//	FAKE_HELP        "fail" exits with an error, "empty" writes nothing, "nocors" leaves out --cors-origins
//	FAKE_DEVICES     the cards that --list-devices prints, one line each, separated by "|" (default: none)
//	FAKE_PLACE       "card" logs the weights on CUDA0 and a "using device" line; default: on the processor
//	FAKE_COMPLETION  "empty" answers an empty text, "wrong" other tokens, "coopmat" an empty text unless
//	                 GGML_VK_DISABLE_COOPMAT=1 is set; default: the tokens of the processor build
//	FAKE_MODE        replaces --mode (the proof does not pass one)
//	FAKE_ARGS        a file that receives the command line, one argument per line
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func main() {
	mode, port, alias, ctx := "ok", "0", "model", 128
	for i, a := range os.Args {
		next := ""
		if i+1 < len(os.Args) {
			next = os.Args[i+1]
		}
		switch a {
		case "--mode":
			mode = next
		case "--port":
			port = next
		case "--alias":
			alias = next
		case "-c":
			ctx, _ = strconv.Atoi(next)
		case "--version":
			fmt.Fprintln(os.Stderr, "version: 13368 (fake)")
			return
		case "--list-devices":
			fmt.Println("Available devices:")
			if d := os.Getenv("FAKE_DEVICES"); d != "" {
				for _, line := range strings.Split(d, "|") {
					fmt.Println("  " + line)
				}
			} else {
				fmt.Println("  (none)")
			}
			return
		case "--help":
			switch os.Getenv("FAKE_HELP") {
			case "fail":
				fmt.Println("help is broken")
				os.Exit(3)
			case "empty":
				return
			case "nocors":
				fmt.Println("--flash-attn --cache-ram --fit --fit-target --reasoning [on|off|auto] --mode --port")
				return
			}
			fmt.Println("--flash-attn --cache-ram --fit --fit-target --reasoning [on|off|auto] --cors-origins ORIGINS --mode --port")
			return
		}
	}
	if m := os.Getenv("FAKE_MODE"); m != "" {
		mode = m
	}
	if f := os.Getenv("FAKE_ARGS"); f != "" {
		os.WriteFile(f, []byte(strings.Join(os.Args[1:], "\n")), 0o644)
	}
	switch mode {
	case "crash":
		for i := 1; i <= 60; i++ {
			fmt.Printf("line %d\n", i)
		}
		os.Exit(1)
	case "mute":
		os.Exit(4)
	case "deaf":
		time.Sleep(time.Minute)
	}
	if os.Getenv("FAKE_PLACE") == "card" {
		fmt.Println("llama_model_load_from_file_impl: using device CUDA0 (NVIDIA Fake (rev 2)) (0000:03:00.0) - 7000 MiB free")
		fmt.Println("load_tensors: loading model tensors, this can take a while... (load_mode = mmap)")
		fmt.Println("load_tensors: offloaded 5/5 layers to GPU")
		fmt.Println("load_tensors:        CUDA0 model buffer size =     1.12 MiB")
		fmt.Println("load_tensors:    CUDA_Host model buffer size =     0.10 MiB")
	} else {
		fmt.Println("load_tensors: loading model tensors, this can take a while... (load_mode = mmap)")
		fmt.Println("load_tensors: offloaded 5/5 layers to GPU")
		fmt.Println("load_tensors:   CPU_Mapped model buffer size =     1.12 MiB")
	}
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"status":"ok"}`)) })
	http.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) { // like b13368
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": alias, "aliases": []string{alias},
			"object": "model", "meta": map[string]any{"n_ctx": ctx, "n_ctx_train": 4096}}}})
	})
	http.HandleFunc("/props", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"default_generation_settings": map[string]any{"n_ctx": ctx}})
	})
	http.HandleFunc("/completion", func(w http.ResponseWriter, r *http.Request) {
		text, tokens := ", there was a little girl named Lily.", []int{432, 383, 286, 261, 376, 298}
		switch os.Getenv("FAKE_COMPLETION") {
		case "empty":
			text, tokens = "", []int{}
		case "wrong":
			text, tokens = "zzzz zzzz", []int{7, 7, 7, 7}
		case "coopmat":
			if os.Getenv("GGML_VK_DISABLE_COOPMAT") != "1" {
				text, tokens = "", []int{}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"content": text, "tokens": tokens})
	})
	if err := http.ListenAndServe("127.0.0.1:"+port, nil); err != nil {
		fmt.Println(err)
		os.Exit(2)
	}
}
