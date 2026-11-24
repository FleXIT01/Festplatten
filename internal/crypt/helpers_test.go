package crypt

import (
	"crypto/sha1"
	"hash"
	"strconv"
)

type hashH = hash.Hash

func sha1New() hash.Hash      { return sha1.New() }
func fmtUint(v uint32) string { return strconv.FormatUint(uint64(v), 10) }
