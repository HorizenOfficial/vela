package versioned_leveldb

// This file is used to export unexported identifiers for testing purposes.
// In this way we can achieve selective exposure of symbols (they are private to the world but public for the tests)

var (
	// TestAppStatePrefix is the prefix for application state keys.
	TestAppStatePrefix = appStatePrefix
	// TestWasmPrefix is the prefix for wasm bytecode keys.
	TestWasmPrefix = wasmPrefix
)

// VersionsKeyForApp_ForTest exposes the internal versionsKeyForApp function for testing purposes.
func VersionsKeyForApp_ForTest(appID uint64) [ConstantsHashLength]byte {
	return versionsKeyForApp(appID)
}

// ChangeSetKeyForApp_ForTest exposes the internal changeSetKeyForApp function for testing purposes.
func ChangeSetKeyForApp_ForTest(appID uint64, versionID []byte) []byte {
	return changeSetKeyForApp(appID, versionID)
}

// GetAdapter_ForTest returns the underlying VersionedLevelDbStorageAdapter instance for testing purposes.
func (vdl *LevelDBDataLayer) GetAdapter_ForTest() *VersionedLevelDbStorageAdapter {
	return vdl.VersionedLevelDBAppStateStore.getAdapter()
}

// TestGenerateVersionID returns the internal method for testing purposes.
func GenerateVersionID_ForTest(key []byte, data []byte) []byte {
	return generateVersionID(key, data)
}
