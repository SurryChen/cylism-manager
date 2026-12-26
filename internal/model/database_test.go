package model

import "testing"

func TestDatabasePrivilegeHelpersKeepLegacyBindingsCompatible(t *testing.T) {
	normalized, err := NormalizeDatabasePrivileges([]string{"DELETE", "SELECT", "DELETE"})
	if err != nil || len(normalized) != 2 || normalized[0] != DatabasePrivilegeSelect || normalized[1] != DatabasePrivilegeDelete {
		t.Fatalf("unexpected normalized privileges: %v %v", normalized, err)
	}
	if _, err := NormalizeDatabasePrivileges([]string{"SELECT", "DROP"}); err == nil {
		t.Fatal("DDL privilege was accepted as a runtime permission")
	}
	if _, err := NormalizeDatabasePrivileges(nil); err == nil {
		t.Fatal("empty runtime privilege set was accepted")
	}

	for _, test := range []struct {
		mode        string
		allowDelete bool
		want        []string
	}{
		{mode: "read_only", want: []string{"SELECT"}},
		{mode: "read_write", want: []string{"SELECT", "INSERT", "UPDATE"}},
		{mode: "read_write", allowDelete: true, want: []string{"SELECT", "INSERT", "UPDATE", "DELETE"}},
	} {
		binding := DatabaseBinding{AccessMode: test.mode, AllowDelete: test.allowDelete}
		got := DatabaseBindingPrivileges(binding)
		if len(got) != len(test.want) {
			t.Fatalf("legacy %s/%v: got %v want %v", test.mode, test.allowDelete, got, test.want)
		}
		for index := range got {
			if got[index] != test.want[index] {
				t.Fatalf("legacy %s/%v: got %v want %v", test.mode, test.allowDelete, got, test.want)
			}
		}
	}

	custom := DatabaseBinding{AccessMode: "custom", Privileges: []string{"DELETE", "SELECT"}, Tables: []string{"players"}}
	if got := DatabaseBindingPrivileges(custom); len(got) != 2 || got[0] != "SELECT" || got[1] != "DELETE" {
		t.Fatalf("explicit privileges should win over legacy fields: %v", got)
	}
	if got := DatabaseBindingAccessScope(custom); got != DatabaseAccessScopeTables {
		t.Fatalf("scope not inferred from tables: %q", got)
	}
	if got := DatabaseBindingAccessScope(DatabaseBinding{Privileges: []string{"SELECT"}}); got != DatabaseAccessScopeDatabase {
		t.Fatalf("scope not inferred as database: %q", got)
	}
	if got := DatabaseBindingPrivileges(DatabaseBinding{AccessMode: "legacy"}); len(got) != 0 {
		t.Fatalf("legacy binding should not claim managed permissions: %v", got)
	}
}

func TestAccessModeForDatabasePrivileges(t *testing.T) {
	for _, test := range []struct {
		privileges  []string
		accessMode  string
		allowDelete bool
	}{
		{privileges: []string{"SELECT"}, accessMode: "read_only"},
		{privileges: []string{"SELECT", "INSERT", "UPDATE"}, accessMode: "read_write"},
		{privileges: []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, accessMode: "read_write", allowDelete: true},
		{privileges: []string{"SELECT", "DELETE"}, accessMode: "custom", allowDelete: true},
		{privileges: []string{"INSERT", "UPDATE"}, accessMode: "custom"},
	} {
		mode, allowDelete := AccessModeForDatabasePrivileges(test.privileges)
		if mode != test.accessMode || allowDelete != test.allowDelete {
			t.Fatalf("privileges %v: got %q/%v want %q/%v", test.privileges, mode, allowDelete, test.accessMode, test.allowDelete)
		}
	}
}
