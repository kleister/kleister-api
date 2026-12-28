//go:build !cgo

package dex

// sqliteAvailable tells whether the storage of Dex can use SQLite, which
// needs a build with CGO.
const sqliteAvailable = false
