-- The version of rexide that this module belongs to. The picker block restarts
-- a server that has a different version. The flake reads the version from here,
-- and a Go test checks that the binary has the same one.
return "0.2.1"
