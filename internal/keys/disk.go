package keys

// Disk is what kingo-pod can tell about the encryption of the disk that
// holds the keys file: kp keys add and kp doctor warn when it is not
// encrypted.
type Disk struct {
	Known     bool   // false: kingo-pod cannot tell, and says nothing
	Encrypted bool   // encrypted, and the key to it is not open on the disk
	Problem   string // when not Encrypted: what is wrong, a sentence without its full stop
	Advice    string // when not Encrypted: what to do, in whole sentences
}

// NotEncrypted is a disk without encryption; advice says how to turn it
// on.
func NotEncrypted(advice string) Disk {
	return Disk{Known: true, Problem: "Your disk is not encrypted", Advice: advice}
}
