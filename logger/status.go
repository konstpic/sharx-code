package logger

// RuntimeStatus is the emitter's active configuration. It intentionally has
// no endpoint, credentials, or journal entries.
type RuntimeStatus struct {
	EmitLevel string
	Rotation  RotateConfig
	Loki      bool
}

func CurrentRuntimeStatus() RuntimeStatus {
	level := "info"
	switch getMinEmitLevel() {
	case levelRank("debug"):
		level = "debug"
	case levelRank("warn"):
		level = "warning"
	case levelRank("error"):
		level = "error"
	}
	lokiMu.RLock()
	active := false
	if lokiClient != nil {
		select {
		case <-lokiClient.stopCh:
		default:
			active = true
		}
	}
	lokiMu.RUnlock()
	return RuntimeStatus{EmitLevel: level, Rotation: getRotateConfig(), Loki: active}
}
