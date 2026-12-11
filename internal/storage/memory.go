package storage

// Memory is an in-process Store with the same rules as Postgres, for tests
// and quick local runs. Each domain keeps its own state and lock in
// memory_<domain>.go.
type Memory struct {
	*memAccounts
	*memPersist
	*memCDKeys
	*memPeerchat
	*memFESL
	*memSake
	*memNews
}

var _ Store = (*Memory)(nil)

// NewMemory returns an empty store.
func NewMemory() *Memory {
	m := &Memory{
		memAccounts: newMemAccounts(), memPersist: newMemPersist(), memCDKeys: newMemCDKeys(),
		memPeerchat: newMemPeerchat(), memFESL: newMemFESL(), memSake: newMemSake(),
		memNews: newMemNews(),
	}
	return m
}
