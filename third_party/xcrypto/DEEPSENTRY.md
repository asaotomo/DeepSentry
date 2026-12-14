# Pinned SSH compatibility patch

Upstream golang.org/x/crypto v0.60.0; BSD license is preserved. ssh/common.go, cipher.go, mac.go and kex.go add AES-192/256-CBC and HMAC-MD5/MD5-96 to the explicit insecure algorithm registry. Explicit SHA1 GEX permits a 1024-bit group minimum; SHA256 GEX remains at 2048. They are not modern defaults and remain excluded in FIPS mode. Go standard AES/HMAC implementations and upstream SSH CBC packet framing/MAC validation are reused.

Upstream v0.60.0 removed DSA support. DeepSentry retains the v0.58.0 DSA implementation in ssh/deepsentry_legacy_dsa.go, with adapters in keys.go, certs.go and common.go, for existing legacy device profiles. Public parameter size/range checks are preserved; DSA is registered only as an insecure algorithm, never added to SupportedAlgorithms or modern defaults. The SHA1 hash path rejects FIPS mode. Host-key verification and upstream certificate principal validation are unchanged.

Do not update this fork implicitly. Rebase the six modified upstream files and the DSA adapter, then rerun SSH packet/key tests and end-to-end negotiation/transfer regressions. DEEPSENTRY-PATCH.json records upstream file hashes and DSA source provenance.

Unused upstream test trees are omitted; SSH unit tests/fixtures are retained for backend QA. The source does not contain provider keys.

[Upstream source](https://go.googlesource.com/crypto/) · [Package documentation](https://pkg.go.dev/golang.org/x/crypto) · [Upstream contributions](https://go.dev/doc/contribute)
