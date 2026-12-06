package keys

// Disk is what kingo-pod can tell about the encryption of the disk that
// holds the keys file: kp keys add and kp doctor warn when it is not
// encrypted.
type Disk struct {
	Known     bool   // false: kingo-pod cannot tell, and says nothing
	Encrypted bool   // encrypted, and the key to it is not open on the disk
	Problem   string // when not Encrypted: what is wrong, sentences without the last full stop
	Advice    string // when not Encrypted: what to do, in whole sentences
}

// AnyoneReads is what a disk without encryption means for the keys, after
// a Problem's first sentence.
const AnyoneReads = ". Anyone who has your laptop can read your keys"

// NotEncrypted is a disk without encryption; advice says how to turn it
// on.
func NotEncrypted(advice string) Disk {
	return Disk{Known: true, Problem: "Your disk is not encrypted" + AnyoneReads, Advice: advice}
}
