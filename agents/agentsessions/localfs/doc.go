// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package localfs provides helpers for implementing agentsessions
// collectors for agents that record their sessions in local files: a Monitor
// that rediscovers sessions when those files change, a FileContents that
// reads a session's contents from them using cloudeng.io/logging/pagedlog,
// readers for JSON Lines files, and process and lock liveness checks.
package localfs
