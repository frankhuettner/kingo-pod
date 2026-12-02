package sandbox

import "testing"

func TestListensEverywhere(t *testing.T) {
	for cmd, want := range map[string]bool{
		// on every network card
		"python3 -m http.server":                        true,
		"cd site && python3 -m http.server 8000 &":      true,
		"python3 -m http.server 8000 --bind 0.0.0.0":    true,
		"python3 -m http.server -b :: 8000":             true,
		"npx vite --host":                               true,
		"npx vite --host --port 5173":                   true,
		"npm run dev -- --host 0.0.0.0":                 true,
		"vite --host=0.0.0.0":                           true,
		"uvicorn main:app --host 0.0.0.0 --port 8000":   true,
		"next dev -H 0.0.0.0":                           true,
		"jupyter lab --ip='*' --no-browser":             true,
		"jupyter lab --ip '*'":                          true,
		"streamlit run app.py --server.address 0.0.0.0": true,
		"php -S 0.0.0.0:8000":                           true,
		"gunicorn -b 0.0.0.0:8000 app:app":              true,
		"HOST=0.0.0.0 npm start":                        true,
		"flask run --host=::":                           true,
		"sleep 1; python3 -m http.server --bind 127.0.0.1 | tee log; python3 -m http.server 9000": true,
		// on this laptop only, or no server at all
		"python3 -m http.server --bind 127.0.0.1":      false,
		"python3 -m http.server 8000 -b 127.0.0.1":     false,
		"python3 -m http.server --bind=127.0.0.1 8000": false,
		"npx vite --host 127.0.0.1":                    false,
		"npm run dev":                                  false,
		"uvicorn main:app --port 8000":                 false,
		"curl -s http://0.0.0.0:8000/":                 false,
		"curl -H 'Accept: */*' https://example.com":    false,
		"ls -b *":               false,
		"grep -rn 0.0.0.0 .":    false,
		"echo '--host 0.0.0.0'": false,
		`git commit -m "listen on --host 0.0.0.0"`: false,
		"cat notes.md": false,
		"":             false,
	} {
		if got := ListensEverywhere(cmd); got != want {
			t.Errorf("%q: %v", cmd, got)
		}
	}
}
