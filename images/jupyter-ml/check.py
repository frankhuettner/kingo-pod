"""A first neural network trains in Jupyter's Python without the internet,
or the build fails here and not in a student's notebook (plan of step 6,
part 6m): MNIST from the image, a network of two Dense layers as in the
course's notebook, its seeds and determinism, two epochs, the test set, and
a save and load in .h5 (h5py 3.16 against TensorFlow's ~=3.15.1). At the end
the memory it took, for the app's memory in kingo-pod."""

import os
import resource
import time

# no way to the internet: MNIST must come from the image
for name in ("HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"):
    os.environ[name] = "http://127.0.0.1:9"
os.environ["TF_CPP_MIN_LOG_LEVEL"] = "2"

import numpy as np  # noqa: E402
import tensorflow as tf  # noqa: E402
from tensorflow.keras import layers, models  # noqa: E402
from tensorflow.keras.datasets import mnist  # noqa: E402
from tensorflow.keras.utils import to_categorical  # noqa: E402

print("tensorflow", tf.__version__, "keras", tf.keras.__version__)
start = time.time()

(train_images, train_labels), (test_images, test_labels) = mnist.load_data()
assert train_images.shape == (60000, 28, 28) and test_images.shape == (10000, 28, 28)
train_images = train_images.astype("float32") / 255
test_images = test_images.astype("float32") / 255
train_labels = to_categorical(train_labels)
test_labels = to_categorical(test_labels)

tf.keras.utils.set_random_seed(123)
tf.config.experimental.enable_op_determinism()

network = models.Sequential()
network.add(layers.Flatten(input_shape=[28, 28]))
network.add(layers.Dense(512, activation="sigmoid"))
network.add(layers.Dense(10, activation="softmax"))
network.compile(optimizer="rmsprop", loss="categorical_crossentropy", metrics=["accuracy"])
network.fit(train_images, train_labels, epochs=2, batch_size=128, validation_split=0.2, verbose=2)

test_loss, test_acc = network.evaluate(test_images, test_labels, verbose=0)
print(f"test accuracy: {test_acc:.4f}")
if test_acc < 0.9:
    raise SystemExit(f"test accuracy {test_acc}, want at least 0.9")
predictions = network.predict(test_images, verbose=0)
wrong = predictions.argmax(axis=1) != test_labels.argmax(axis=1)
print("wrong:", int(wrong.sum()))

network.save("/tmp/kingo-mnist.h5")
again = tf.keras.models.load_model("/tmp/kingo-mnist.h5")
if not np.allclose(again.predict(test_images[:5], verbose=0), predictions[:5], atol=1e-6):
    raise SystemExit("the network loaded from .h5 predicts other values")
print("saves and loads: .h5")

# ru_maxrss is in KiB under Linux
print(f"seconds: {time.time() - start:.0f}, peak memory: {resource.getrusage(resource.RUSAGE_SELF).ru_maxrss / 1024:.0f} MB")
