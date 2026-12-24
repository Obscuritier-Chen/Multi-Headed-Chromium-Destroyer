package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// resolveSrcRoot 兼容从 src/server 或仓库根目录启动
func resolveSrcRoot() string {
	for _, candidate := range []string{"..", "src"} {
		if info, err := os.Stat(filepath.Join(candidate, "web_node")); err == nil && info.IsDir() {
			return candidate
		}
	}
	log.Fatal("cannot locate src directory containing web_node")
	return ""
}

func main() {
	srcRoot := resolveSrcRoot()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	store, err := OpenStore(ctx)
	cancel()
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close(context.Background())
	log.Println("mongodb connected")

	indexPath := filepath.Join(srcRoot, "web_node", "index.html")
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, indexPath)
	})

	// 仅暴露浏览器端运行所需的 3 个目录，不暴露 Go / Rust 源码
	http.Handle("/src/web_node/",
		http.StripPrefix("/src/web_node/", http.FileServer(http.Dir(filepath.Join(srcRoot, "web_node")))))
	http.Handle("/src/computing/",
		http.StripPrefix("/src/computing/", http.FileServer(http.Dir(filepath.Join(srcRoot, "evo-rs", "pkg")))))
	http.Handle("/src/evaluating/",
		http.StripPrefix("/src/evaluating/", http.FileServer(http.Dir(filepath.Join(srcRoot, "triangle-fitness", "pkg")))))

	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})

	addr := ":8080"
	log.Printf("server listening on http://localhost%s/", addr)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal(err)
	}
}
