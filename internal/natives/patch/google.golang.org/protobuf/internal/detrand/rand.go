//go:build goesm

// Copyright 2018 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of protobuf's internal/detrand, which varies the output of
// protojson and prototext between builds, with a space here and there, by a
// hash of the program's own file. A browser and a Worker have no such file and
// always got 0, as after Disable. The hash kept package os, with its files, in
// every program with a protobuf message.
package detrand

// binaryHash returns the seed of the package's functions.
func binaryHash() uint64 { return 0 }
