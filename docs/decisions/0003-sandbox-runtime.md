# Separate host and runner

The host controls sandbox lifecycle. A separately built runner executes inside the sandbox. Keep messages in `internal/runtime/protocol` so both binaries can use them without importing each other's implementation. Verify changes against both builds and preserve compatibility with deployed runner images.
