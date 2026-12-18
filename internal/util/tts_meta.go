package util

import "context"

// TTSRequestMeta carries per-sentence playback buffer & priority hints from
// TTSManager to HTTP-based TTS providers (e.g., OpenAI/VieNeu local pool router).
type TTSRequestMeta struct {
	Priority string // "high" (first sentence / low buffer) or "normal" (buffered continuation)
	BufferMs int    // approximate milliseconds of audio still queued for playback
}

type ttsRequestMetaKey struct{}

func WithTTSRequestMeta(ctx context.Context, meta TTSRequestMeta) context.Context {
	return context.WithValue(ctx, ttsRequestMetaKey{}, meta)
}

func TTSRequestMetaFromContext(ctx context.Context) (TTSRequestMeta, bool) {
	if ctx == nil {
		return TTSRequestMeta{}, false
	}
	meta, ok := ctx.Value(ttsRequestMetaKey{}).(TTSRequestMeta)
	return meta, ok
}
