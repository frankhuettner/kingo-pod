//go:build apps

package apps_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mnist is a first neural network as a course's notebook builds it (part
// 6m; Frank, 5 Dec, a colleague's notebook): MNIST from Keras, scaled,
// one-hot labels, fixed seeds, two Dense layers, rmsprop, a validation
// split, the test set and the predictions.
const mnist = `import tensorflow as tf
import numpy as np
from tensorflow.keras.datasets import mnist
from tensorflow.keras.utils import to_categorical
from tensorflow.keras import models, layers
(x, y), (xt, yt) = mnist.load_data()
x, xt = x.astype('float32') / 255, xt.astype('float32') / 255
y, yt = to_categorical(y), to_categorical(yt)
tf.keras.utils.set_random_seed(123)
tf.config.experimental.enable_op_determinism()
net = models.Sequential()
net.add(layers.Flatten(input_shape=[28, 28]))
net.add(layers.Dense(512, activation='sigmoid'))
net.add(layers.Dense(10, activation='softmax'))
net.compile(optimizer='rmsprop', loss='categorical_crossentropy', metrics=['accuracy'])
net.fit(x, y, epochs=3, batch_size=128, validation_split=0.2, verbose=2)
loss, acc = net.evaluate(xt, yt, verbose=0)
wrong = (net.predict(xt, verbose=0).argmax(axis=1) != yt.argmax(axis=1)).sum()
print('test accuracy', round(acc, 3), 'wrong', wrong)`

// The variant ml of Jupyter (part 6m) in a course of its own: the same app
// on the same port, from its own image; the network trains in the app's
// container without downloading MNIST, kingo-pod measures its memory, and
// the agent's way in is there.
func TestJupyterVariantInPodman(t *testing.T) {
	w := newWorld(t)
	dir := w.courseApps("ml-2027", "on = [\"jupyter\"]\nfrom = \"2.0.0\"\nvariants = { jupyter = \"ml\" }\n") // ports +2040
	c := "ml-2027-preview"
	jup := box(c, "jupyter")
	_, errOut := w.up(t, dir)
	for _, want := range []string{"kingo-pod is downloading Jupyter 2026-12-06-tf2.22.0-kingo3 …", "✓ Jupyter is running at http://localhost:10928"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("up did not say %q:\n%s", want, errOut)
		}
	}
	t.Logf("the images:\n%s", w.podmanOut(t, "images", "--format", "{{.Repository}}:{{.Tag}} {{.Size}}"))

	os.WriteFile(filepath.Join(dir, "notebooks", "mnist.ipynb"), []byte(notebook("python3", "python", mnist)), 0o644)
	start := time.Now()
	out, err := w.podman("", "exec", jup, "jupyter", "nbconvert", "--to", "notebook", "--execute", "--ExecutePreprocessor.timeout=900", "--stdout", "work/mnist.ipynb")
	t.Logf("the network trained in %s", time.Since(start).Round(time.Second))
	if err != nil || !strings.Contains(out, "test accuracy 0.9") {
		t.Errorf("mnist: %v %.3000s", err, out)
	}
	if strings.Contains(out, "Downloading data") {
		t.Error("MNIST came from the internet, not from the image")
	}
	// what the container took at most, against what kingo-pod gives it
	// (App.Memory); cgroup v2, the container's own
	peak, _ := w.podman("", "exec", jup, "cat", "/sys/fs/cgroup/memory.peak")
	limit, _ := w.podman("", "exec", jup, "cat", "/sys/fs/cgroup/memory.max")
	t.Logf("memory of Jupyter ml: peak %s bytes, limit %s", strings.TrimSpace(peak), strings.TrimSpace(limit))

	// the agent's way in: jupyter-mcp, as in Jupyter
	if _, out, _ := w.kingo(dir, "apps"); !strings.Contains(out, "Jupyter") {
		t.Errorf("kp apps:\n%s", out)
	}
	if out := w.podmanOut(t, "exec", jup, "jupyter", "server", "extension", "list"); !strings.Contains(out, "jupyter_mcp_server") {
		t.Errorf("no jupyter-mcp:\n%s", out)
	}
	// it waits for a kernel it has just started (part 7e), as in Jupyter
	if out := w.podmanOut(t, "exec", jup, "python", "-c",
		"import inspect, jupyter_mcp_server.utils as u; print('wait_for_ready' in inspect.getsource(u.execute_code_local))"); out != "True" {
		t.Errorf("Jupyter ml's jupyter-mcp does not wait for the kernel: %s", out)
	}
}
