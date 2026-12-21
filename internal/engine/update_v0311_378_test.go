package engine

// #378: the `update rollback` line against Orbit v0.3.11. The released
// installer can end a rollback with containers it cannot vouch for, and
// says so with containers=unknown (engine-events.md, "Health gate and
// rollback"); the launcher must read that line instead of refusing it.
// Written from the design 2026-12-21 (section 4) and the contract, not
// from the parser.

import "testing"

const rollbackUnknown378 = "update rollback result=incomplete files=restored containers=unknown data=unchanged backup=/srv/orbit/backups/orbit-20261127-101500.tar"

func TestParseUpdateRollback378_ContainersUnknownIsRead(t *testing.T) {
	r, ok, err := ParseUpdateRollback(rollbackUnknown378)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v, want the line read", ok, err)
	}
	want := UpdateRollback{Result: "incomplete", Files: "restored", Containers: "unknown", Data: "unchanged", Backup: "/srv/orbit/backups/orbit-20261127-101500.tar"}
	if r != want {
		t.Errorf("rollback = %+v, want %+v", r, want)
	}
}

func TestParseUpdateRollback378_ContainersUnknownWithEveryOtherValue(t *testing.T) {
	for _, result := range []string{"complete", "incomplete"} {
		for _, files := range []string{"restored", "kept"} {
			for _, data := range []string{"restored", "unchanged", "interrupted"} {
				line := "update rollback result=" + result + " files=" + files + " containers=unknown data=" + data + " backup=/b/my%20dir/o.tar future=1"
				r, ok, err := ParseUpdateRollback(line)
				if !ok || err != nil {
					t.Errorf("%s: ok=%v err=%v", line, ok, err)
					continue
				}
				want := UpdateRollback{Result: result, Files: files, Containers: "unknown", Data: data, Backup: "/b/my dir/o.tar"}
				if r != want {
					t.Errorf("%s: got %+v, want %+v", line, r, want)
				}
			}
		}
	}
}

// Guard: only the installer's four words are read for containers; the
// others stay an error with no value.
func TestParseUpdateRollback378_OtherContainersWordsAreStillRefused(t *testing.T) {
	for _, v := range []string{"sideways", "Unknown", "UNKNOWN", "none", "running", "", "unknown2"} {
		line := "update rollback result=incomplete files=restored containers=" + v + " data=unchanged backup=/b/o.tar"
		if r, ok, err := ParseUpdateRollback(line); !ok || err == nil || r != (UpdateRollback{}) {
			t.Errorf("containers=%q: got %+v ok=%v err=%v, want an error and no value", v, r, ok, err)
		}
	}
}

// Guard: unknown is the containers word only; the other fields keep their
// own enumerations.
func TestParseUpdateRollback378_UnknownIsNotAWordForTheOtherFields(t *testing.T) {
	for _, line := range []string{
		"update rollback result=unknown files=restored containers=stopped data=unchanged backup=/b/o.tar",
		"update rollback result=incomplete files=unknown containers=stopped data=unchanged backup=/b/o.tar",
		"update rollback result=incomplete files=restored containers=stopped data=unknown backup=/b/o.tar",
	} {
		if r, ok, err := ParseUpdateRollback(line); !ok || err == nil || r != (UpdateRollback{}) {
			t.Errorf("%q: got %+v ok=%v err=%v, want an error and no value", line, r, ok, err)
		}
	}
}

// Guard: the three words the contract already had still read.
func TestParseUpdateRollback378_PreviousAndStoppedStillRead(t *testing.T) {
	for _, v := range []string{"previous", "stopped"} {
		line := "update rollback result=incomplete files=kept containers=" + v + " data=interrupted backup=/b/o.tar"
		r, ok, err := ParseUpdateRollback(line)
		if !ok || err != nil || r.Containers != v {
			t.Errorf("containers=%s: got %+v ok=%v err=%v", v, r, ok, err)
		}
	}
}
