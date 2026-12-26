package operations

import (
	"strings"
	"testing"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
)

func TestValidateProvisionRequestSupportsExplicitPermissionsAndScopes(t *testing.T) {
	base := func() Request {
		return Request{
			ApplicationID: 1, TemplateID: 2, BindingRole: model.DatabaseBindingAdditional,
			Name: "游戏数据", Prefix: "GAME_DATA", DatabaseName: "game_data", DatabaseUser: "reader",
			UseExistingDatabase: true, UseExistingAccount: true, DatabasePassword: "secret",
			AccessScope: model.DatabaseAccessScopeDatabase,
			Privileges:  []string{"DELETE", "SELECT", "DELETE"},
		}
	}

	t.Run("whole database custom privileges", func(t *testing.T) {
		req := base()
		if err := validateProvisionRequest(&req); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(req.Privileges, ","); got != "SELECT,DELETE" {
			t.Fatalf("privileges = %s", got)
		}
		if req.AccessMode != "custom" || !req.AllowDelete || req.AccessScope != model.DatabaseAccessScopeDatabase {
			t.Fatalf("unexpected normalized request: %+v", req)
		}
	})

	t.Run("specified tables custom privileges", func(t *testing.T) {
		req := base()
		req.AccessScope = model.DatabaseAccessScopeTables
		req.Tables = []string{"orders", "players"}
		req.Privileges = []string{"UPDATE", "SELECT"}
		if err := validateProvisionRequest(&req); err != nil {
			t.Fatal(err)
		}
		if req.Tables[0] != "orders" || req.Tables[1] != "players" || req.AccessMode != "custom" || req.AllowDelete {
			t.Fatalf("unexpected table request: %+v", req)
		}
	})

	t.Run("legacy modes remain accepted", func(t *testing.T) {
		req := base()
		req.Privileges = nil
		req.AccessScope = ""
		req.AccessMode = "read_only"
		if err := validateProvisionRequest(&req); err != nil {
			t.Fatal(err)
		}
		if strings.Join(req.Privileges, ",") != "SELECT" || req.AccessMode != "read_only" || req.AccessScope != model.DatabaseAccessScopeDatabase {
			t.Fatalf("unexpected legacy normalization: %+v", req)
		}
	})

	for _, test := range []struct {
		name   string
		mutate func(*Request)
		want   string
	}{
		{name: "missing privileges", mutate: func(req *Request) { req.Privileges = nil; req.AccessScope = "" }, want: "请至少选择"},
		{name: "invalid privilege", mutate: func(req *Request) { req.Privileges = []string{"SELECT", "DROP"} }, want: "权限无效"},
		{name: "specified tables without names", mutate: func(req *Request) { req.AccessScope = model.DatabaseAccessScopeTables }, want: "至少需要填写一张数据表"},
		{name: "whole database with table names", mutate: func(req *Request) { req.Tables = []string{"players"} }, want: "整库授权不能同时指定数据表"},
		{name: "legacy and new permissions differ", mutate: func(req *Request) { req.AccessMode = "read_write" }, want: "权限参数不一致"},
		{name: "tables on new database", mutate: func(req *Request) {
			req.AccessScope = model.DatabaseAccessScopeTables
			req.Tables = []string{"players"}
			req.UseExistingDatabase = false
			req.UseExistingAccount = false
			req.DatabasePassword = ""
		}, want: "已有数据库"},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := base()
			test.mutate(&req)
			err := validateProvisionRequest(&req)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want error containing %q", err, test.want)
			}
		})
	}

	primary := base()
	primary.BindingRole = model.DatabaseBindingPrimary
	if err := validateProvisionRequest(&primary); err == nil || !strings.Contains(err.Error(), "主数据库权限") {
		t.Fatalf("primary binding with runtime privileges accepted: %v", err)
	}

	t.Run("existing account permission sync", func(t *testing.T) {
		req := base()
		req.SyncPermissions = true
		if err := validateProvisionRequest(&req); err != nil {
			t.Fatal(err)
		}
		invalid := base()
		invalid.SyncPermissions = true
		invalid.UseExistingAccount = false
		invalid.DatabasePassword = ""
		if err := validateProvisionRequest(&invalid); err == nil || !strings.Contains(err.Error(), "已有运行账号") {
			t.Fatalf("sync without existing account accepted: %v", err)
		}
	})
}

func TestFinalizeProvisionPersistsNormalizedRuntimePermissions(t *testing.T) {
	service, _ := testService(t)
	cluster := model.Cluster{Name: "apps", Status: "ready", Distribution: "k3s"}
	if err := service.store.DB().Create(&cluster).Error; err != nil {
		t.Fatal(err)
	}
	project := model.Project{Name: "Personal", Slug: "personal", OwnerID: 1}
	if err := service.store.DB().Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	environment := model.Environment{ProjectID: project.ID, ClusterID: cluster.ID, Name: "testing", Namespace: "personal-testing"}
	if err := service.store.DB().Create(&environment).Error; err != nil {
		t.Fatal(err)
	}
	app := model.Application{Name: "cylism-ai", ProjectID: project.ID, EnvironmentID: environment.ID}
	if err := service.store.DB().Create(&app).Error; err != nil {
		t.Fatal(err)
	}
	template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "testing", Enabled: true, Revision: 1, Spec: `{"image":"registry/app:1.0"}`}
	if err := service.store.DB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	instance := model.DatabaseInstance{Name: "rds", Mode: "external", Host: "mysql.internal", Port: 3306, Status: "registered"}
	if err := service.store.DB().Create(&instance).Error; err != nil {
		t.Fatal(err)
	}
	task := model.DatabaseOperation{Kind: "provision", Target: Reference(instance.ID)}
	if err := service.store.DB().Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	input := jobInput{Provision: &provisionInput{
		BindingRole: model.DatabaseBindingAdditional, ApplicationID: app.ID, TemplateID: template.ID,
		Prefix: "GAME_DATA", Name: "游戏数据", DatabaseName: "game_data", Username: "game_reader", Password: "secret",
		AccessScope: model.DatabaseAccessScopeTables, Privileges: []string{"DELETE", "SELECT"},
		Tables: []string{"players"}, AppHost: "mysql.internal", AppPort: 3306,
		UseExistingDatabase: true, UseExistingAccount: true,
	}}
	if err := service.store.DB().Transaction(func(tx *gorm.DB) error { return service.finalizeProvision(tx, &task, input) }); err != nil {
		t.Fatal(err)
	}
	var binding model.DatabaseBinding
	if err := service.store.DB().Where("template_id = ?", template.ID).First(&binding).Error; err != nil {
		t.Fatal(err)
	}
	if binding.AccessScope != model.DatabaseAccessScopeTables || strings.Join(binding.Privileges, ",") != "SELECT,DELETE" ||
		binding.AccessMode != "custom" || !binding.AllowDelete || len(binding.Tables) != 1 || binding.Tables[0] != "players" {
		t.Fatalf("unexpected persisted binding: %+v", binding)
	}
}
