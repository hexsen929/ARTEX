package server

import "testing"

// 破甲角色闸：worker/assistant/main 允许，planner/goals 与未知角色一律拒绝。
func TestArmorRoleAllowed(t *testing.T) {
	for _, role := range []string{"worker", "assistant", "main"} {
		if !armorRoleAllowed(role) {
			t.Errorf("role %q 应允许注入破甲文本", role)
		}
	}
	for _, role := range []string{"planner", "goals", "custom", ""} {
		if armorRoleAllowed(role) {
			t.Errorf("role %q 不应允许注入破甲文本", role)
		}
	}
}
