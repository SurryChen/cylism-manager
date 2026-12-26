package operations

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/cylism/cylism-manager/internal/model"
	"github.com/cylism/cylism-manager/internal/security"
	application "github.com/cylism/cylism-manager/internal/service/application"
	"gorm.io/gorm"
)

func TestDatabaseNamesForFlow(t *testing.T) {
	databaseName, username, err := databaseNamesForFlow("Cylism-AI")
	if err != nil || databaseName != "cylism_ai" || username != "svc_cylism_ai" {
		t.Fatalf("unexpected flow names: %q %q %v", databaseName, username, err)
	}
	if _, _, err = databaseNamesForFlow(strings.Repeat("a", 30)); err == nil {
		t.Fatal("overlong MySQL account was accepted")
	}
}

func TestProvisionScriptCreatesOnlyTheSelectedSchemaAndScopedAccount(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := json.Marshal(jobScript)
	input, _ := json.Marshal(jobInput{Kind: "provision", Channel: "", Target: &endpoint{Host: "mysql.internal", Port: 3306, User: "admin", Password: "admin-password"}, Provision: &provisionInput{DatabaseName: "cylism_ai", Username: "svc_cylism_ai", Password: "app-password", AppHost: "mysql.internal", AppPort: 3306}})
	program := `import builtins,io,json,os,sys,types
script=json.loads(sys.stdin.readline()); request=json.loads(sys.stdin.readline()); read_only=json.loads(sys.stdin.readline()); queries=[]
class Result:
 def __init__(self, row=None): self.row=row
 def fetch_one(self): return self.row
 def fetch_all(self): return []
 def get_column_names(self): return []
class Session:
 def run_sql(self,sql,args=None):
  queries.append((sql,args))
  if sql.startswith('SELECT @@global.read_only'): return Result([read_only])
  return Result()
 def close(self): pass
class Shell:
 def open_session(self,options): return Session()
shell=Shell(); sys.modules['mysqlsh']=types.SimpleNamespace(globals=types.SimpleNamespace(shell=shell,util=object()))
original_open=builtins.open
def fake_open(path,*args,**kwargs):
 if path=='/run/task/input.json': return io.StringIO(json.dumps(request))
 return original_open(path,*args,**kwargs)
builtins.open=fake_open; os.environ['CYLISM_PHASE']='0'
try: exec(compile(script,'job.py','exec'))
except SystemExit:
 assert read_only
sql=[statement for statement,_ in queries]
if read_only:
 assert len(sql)==1 and sql[0].startswith('SELECT @@global.read_only')
else:
 assert any(statement.startswith('CREATE DATABASE '+chr(96)+'cylism_ai'+chr(96)) for statement in sql)
 assert any(statement.startswith("CREATE USER 'svc_cylism_ai'@'%'") for statement in sql)
 grant=next(statement for statement in sql if statement.startswith('GRANT '))
 assert ' ON '+chr(96)+'cylism_ai'+chr(96)+'.* TO ' in grant and 'ALL PRIVILEGES' not in grant
os.write(_event_fd,b'verified')
`
	for _, mode := range []struct{ readOnly, expected string }{
		{"false", `"done": true`},
		{"true", `"error": "provision_target_read_only"`},
	} {
		command := exec.Command(python, "-c", program)
		command.Stdin = strings.NewReader(string(script) + "\n" + string(input) + "\n" + mode.readOnly + "\n")
		output, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(output), "verified") || !strings.Contains(string(output), mode.expected) {
			t.Fatalf("provision script with read_only=%s: %v\n%s", mode.readOnly, err, output)
		}
	}
}

func TestProvisionScriptDoesNotCreateAnUnrecognizedExistingDatabaseTarget(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := json.Marshal(jobScript)
	input, _ := json.Marshal(jobInput{Kind: "provision", Target: &endpoint{Host: "mysql.internal", Port: 3306, User: "admin", Password: "admin-password"}, Provision: &provisionInput{
		ApplicationID: 1, DatabaseName: "legacy_ai", Username: "svc_cylism_ai", Password: "app-password", RequireExistingDatabase: true,
	}})
	program := `import builtins,io,json,os,sys,types
script=json.loads(sys.stdin.readline()); request=json.loads(sys.stdin.readline()); queries=[]
class Result:
 def __init__(self, row=None): self.row=row
 def fetch_one(self): return self.row
 def fetch_all(self): return []
 def get_column_names(self): return []
class Session:
 def run_sql(self,sql,args=None):
  queries.append((sql,args))
  if sql.startswith('SELECT @@global.read_only'): return Result([False])
  return Result()
 def close(self): pass
class Shell:
 def open_session(self,options): return Session()
shell=Shell(); sys.modules['mysqlsh']=types.SimpleNamespace(globals=types.SimpleNamespace(shell=shell,util=object()))
original_open=builtins.open
def fake_open(path,*args,**kwargs):
 if path=='/run/task/input.json': return io.StringIO(json.dumps(request))
 return original_open(path,*args,**kwargs)
builtins.open=fake_open; os.environ['CYLISM_PHASE']='0'
try: exec(compile(script,'job.py','exec'))
except SystemExit: pass
assert not any(statement.startswith('CREATE DATABASE') for statement,_ in queries)
os.write(_event_fd,b'checked')
`
	command := exec.Command(python, "-c", program)
	command.Stdin = strings.NewReader(string(script) + "\n" + string(input) + "\n")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "database_missing") || !strings.Contains(string(output), "checked") {
		t.Fatalf("existing database request did not fail safely: %v\n%s", err, output)
	}
}

func TestProvisionScriptValidatesExistingBusinessAccountWithoutChangingIt(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := json.Marshal(jobScript)
	input, _ := json.Marshal(jobInput{Kind: "provision", Target: &endpoint{Host: "mysql.internal", Port: 3306, User: "admin", Password: "admin-password"}, Provision: &provisionInput{
		ApplicationID: 1, DatabaseName: "legacy_ai", Username: "legacy_user", Password: "account-password", RequireExistingDatabase: true, UseExistingAccount: true,
	}})
	program := `import builtins,io,json,os,sys,types
script=json.loads(sys.stdin.readline()); request=json.loads(sys.stdin.readline()); test=json.loads(sys.stdin.readline())
queries=[]; selected_schemas=[]
request['provision']['check_migration_privileges']=test['Migration']
request['provision']['access_mode']=test['AccessMode']
request['provision']['privileges']=test['Privileges']
request['provision']['access_scope']=test['AccessScope']
request['provision']['tables']=test['Tables']
request['provision']['check_only']=bool(test['AccessMode'])
class Result:
 def __init__(self,rows): self.rows=rows
 def fetch_one(self): return self.rows[0]
 def fetch_all(self): return self.rows
class Session:
 def run_sql(self,sql,args=None):
  queries.append(sql)
  if sql.startswith('SELECT @@global.read_only'): return Result([(test['ReadOnly'],)])
  if sql.startswith('SHOW VARIABLES'): return Result([('partial_revokes', 'ON' if test['PartialRevokes'] else 'OFF'), ('lower_case_table_names', '0')])
  if sql == 'SELECT VERSION()': return Result([('8.0.44',)])
  if sql == 'SELECT CURRENT_ROLE()': return Result([(test['Roles'] or 'NONE',)])
  if sql == 'SHOW GRANTS FOR CURRENT_USER' + (' USING ' + test['Roles'] if test['Roles'] else ''):
   return Result([(grant,) for grant in test['Grants']])
  if sql.startswith('SELECT TABLE_NAME'): return Result([(args[1],)])
  if sql == 'USE ' + chr(96) + 'legacy_ai' + chr(96):
   if test['DatabaseMissing']:
    error = RuntimeError('raw connection error')
    error.code = 1049
    raise error
   selected_schemas.append('legacy_ai')
   return Result([])
  raise AssertionError('unexpected SQL')
 def close(self): pass
class Shell:
 def open_session(self,options):
  assert options['user']=='legacy_user' and options['password']=='account-password'
  return Session()
shell=Shell(); sys.modules['mysqlsh']=types.SimpleNamespace(globals=types.SimpleNamespace(shell=shell,util=object()))
original_open=builtins.open
def fake_open(path,*args,**kwargs):
 if path=='/run/task/input.json': return io.StringIO(json.dumps(request))
 return original_open(path,*args,**kwargs)
builtins.open=fake_open; os.environ['CYLISM_PHASE']='0'
try: exec(compile(script,'job.py','exec'))
except SystemExit: pass
assert selected_schemas == ([] if test['Failure'] else ['legacy_ai'])
assert all(query.startswith(('SELECT ', 'SHOW ', 'USE ')) for query in queries)
os.write(_event_fd,b'account-verified')
`
	for _, test := range []struct {
		Name, Failure, Roles, AccessMode, AccessScope        string
		Migration, ReadOnly, PartialRevokes, DatabaseMissing bool
		Grants, Tables, Privileges                           []string
	}{
		{Name: "read-only table on replica", AccessMode: "read_only", ReadOnly: true, Tables: []string{"players"}, Grants: []string{"GRANT USAGE ON *.* TO user", "GRANT SELECT ON `legacy_ai`.`players` TO user"}},
		{Name: "write scope on one table", AccessMode: "read_write", Tables: []string{"notes"}, Grants: []string{"GRANT SELECT, INSERT, UPDATE ON `legacy_ai`.`notes` TO user"}},
		{Name: "custom select and delete on one table", AccessMode: "custom", AccessScope: "tables", Privileges: []string{"SELECT", "DELETE"}, Tables: []string{"players"}, Grants: []string{"GRANT SELECT, DELETE ON `legacy_ai`.`players` TO user"}},
		{Name: "custom missing delete privilege", AccessMode: "custom", AccessScope: "tables", Privileges: []string{"SELECT", "DELETE"}, Tables: []string{"players"}, Failure: "provision_missing_privileges:DELETE", Grants: []string{"GRANT SELECT ON `legacy_ai`.`players` TO user"}},
		{Name: "whole database select and insert", AccessMode: "custom", AccessScope: "database", Privileges: []string{"SELECT", "INSERT"}, Grants: []string{"GRANT SELECT, INSERT ON `legacy\\_ai`.* TO user"}},
		{Name: "inconsistent scope rejected", AccessMode: "custom", AccessScope: "database", Privileges: []string{"SELECT"}, Tables: []string{"players"}, Failure: "provision_scope_invalid", Grants: []string{"GRANT SELECT ON `legacy_ai`.`players` TO user"}},
		{Name: "extra table rejected", AccessMode: "read_only", Tables: []string{"players"}, Failure: "provision_privileges_too_broad", Grants: []string{"GRANT SELECT ON `legacy_ai`.`players` TO user", "GRANT SELECT ON `legacy_ai`.`notes` TO user"}},
		{Name: "extra privilege rejected", AccessMode: "read_only", Tables: []string{"players"}, Failure: "provision_privileges_too_broad", Grants: []string{"GRANT SELECT, UPDATE ON `legacy_ai`.`players` TO user"}},
		{Name: "wildcard schema rejected", AccessMode: "read_only", Failure: "provision_privileges_too_broad", Grants: []string{"GRANT SELECT ON `legacy_ai`.* TO user"}},
		{Name: "exact schema accepted", AccessMode: "read_only", Grants: []string{"GRANT SELECT ON `legacy\\_ai`.* TO user"}},
		{Name: "write privilege missing", AccessMode: "read_write", Tables: []string{"notes"}, Failure: "provision_missing_privileges:UPDATE", Grants: []string{"GRANT SELECT, INSERT ON `legacy_ai`.`notes` TO user"}},
		{Name: "escaped target schema with migration", Migration: true, Grants: []string{"GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, REFERENCES ON `legacy\\_ai`.* TO user"}},
		{Name: "runtime only", Grants: []string{"GRANT SELECT, INSERT, UPDATE, DELETE ON `legacy_ai`.* TO user"}},
		{Name: "database does not exist", DatabaseMissing: true, Failure: "mysql_command_failed@provision_select_database@1:1049", Grants: []string{"GRANT SELECT, INSERT, UPDATE, DELETE ON *.* TO user"}},
		{Name: "read only replica", ReadOnly: true, Failure: "provision_target_read_only"},
		{Name: "only grants on other schemas and individual tables", Failure: "provision_missing_privileges:SELECT,INSERT,UPDATE,DELETE", Grants: []string{"GRANT ALL PRIVILEGES ON `other_ai`.* TO user", "GRANT SELECT ON `legacy_ai`.`users` TO user"}},
		{Name: "migration privileges missing", Migration: true, Failure: "provision_missing_privileges:CREATE,ALTER,DROP,INDEX,REFERENCES", Grants: []string{"GRANT SELECT, INSERT, UPDATE, DELETE ON `legacy_ai`.* TO user"}},
		{Name: "enabled role", Roles: "`app_role`@`%`", Grants: []string{"GRANT ALL PRIVILEGES ON `legacy_ai`.* TO user"}},
		{Name: "partial revoke limits global grant", PartialRevokes: true, Failure: "provision_missing_privileges:DELETE", Grants: []string{"GRANT SELECT, INSERT, UPDATE, DELETE ON *.* TO user", "REVOKE DELETE ON `legacy_ai`.* FROM user"}},
		{Name: "literal percent with partial revokes", PartialRevokes: true, Failure: "provision_missing_privileges:SELECT,INSERT,UPDATE,DELETE", Grants: []string{"GRANT ALL PRIVILEGES ON `legacy%`.* TO user"}},
	} {
		t.Run(test.Name, func(t *testing.T) {
			fixture, _ := json.Marshal(test)
			command := exec.Command(python, "-c", program)
			command.Stdin = strings.NewReader(string(script) + "\n" + string(input) + "\n" + string(fixture) + "\n")
			output, err := command.CombinedOutput()
			want := `"done": true`
			if test.Failure != "" {
				want = `"error": "` + test.Failure + `"`
			}
			if err != nil || !strings.Contains(string(output), "account-verified") || !strings.Contains(string(output), want) || strings.Contains(string(output), "account-password") {
				t.Fatalf("unexpected existing account validation: %v\n%s", err, output)
			}
		})
	}
}

func TestQueueProvisionEncryptsGeneratedCredentialsAndBindsTemplate(t *testing.T) {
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
	template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "testing", Enabled: true, Revision: 3, Spec: `{"image":"registry/app:1.0","config":{"LOG_LEVEL":"info"}}`}
	if err := service.store.DB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	adminPassword, _ := security.Encrypt(service.key, "admin-password")
	instance := model.DatabaseInstance{Name: "rds", Mode: "external", Host: "mysql.internal", Port: 3306, AdminUsername: "admin", EncryptedAdmin: adminPassword, Status: "registered"}
	if err := service.store.DB().Create(&instance).Error; err != nil {
		t.Fatal(err)
	}
	task, err := service.Queue(context.Background(), Request{Kind: "provision", EnvironmentID: environment.ID, DatabaseInstanceID: instance.ID, NodeName: "worker", ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE"})
	if err != nil {
		t.Fatal(err)
	}
	var request Request
	if err := json.Unmarshal([]byte(task.Spec), &request); err != nil {
		t.Fatal(err)
	}
	if request.DatabaseName != "cylism_ai" || request.DatabaseUser != "svc_cylism_ai" || request.TemplateRevision != template.Revision {
		t.Fatalf("unexpected safe task specification: %+v", request)
	}
	if strings.Contains(task.Spec, "admin-password") || strings.Contains(task.Spec, "Password") {
		t.Fatalf("task spec contains credentials: %s", task.Spec)
	}
	plain, err := security.Decrypt(service.key, task.EncryptedInput)
	if err != nil {
		t.Fatal(err)
	}
	var input jobInput
	if err = json.Unmarshal([]byte(plain), &input); err != nil {
		t.Fatal(err)
	}
	if input.Target.Password != "admin-password" || input.Provision == nil || input.Provision.Password == "" || input.Provision.DatabaseName != "cylism_ai" {
		t.Fatal("encrypted task input is missing required credentials")
	}
	if strings.Contains(plain, task.Spec) {
		t.Fatal("test expected distinct safe task specification and encrypted input")
	}
}

func TestQueueProvisionCanCreateAnAccountOnAReplicationSource(t *testing.T) {
	service, _ := testService(t)
	cluster := model.Cluster{Name: "apps", Status: "ready", Distribution: "k3s"}
	mustCreate(t, service, &cluster)
	project := model.Project{Name: "Personal", Slug: "personal", OwnerID: 1}
	mustCreate(t, service, &project)
	environment := model.Environment{ProjectID: project.ID, ClusterID: cluster.ID, Name: "testing", Namespace: "personal-testing"}
	mustCreate(t, service, &environment)
	app := model.Application{Name: "cylism-ai", ProjectID: project.ID, EnvironmentID: environment.ID}
	mustCreate(t, service, &app)
	template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "testing", Enabled: true, Revision: 3, Spec: `{"image":"registry/app:1.0","config":{"DATABASE_NAME":"old_ai"},"migration":{"enabled":true,"database_prefix":"DATABASE"}}`}
	mustCreate(t, service, &template)
	oldPassword, _ := security.Encrypt(service.key, "old-admin-password")
	oldInstance := model.DatabaseInstance{Name: "old", Mode: "external", Host: "old.mysql.internal", Port: 3306, AdminUsername: "admin", EncryptedAdmin: oldPassword, Status: "registered"}
	mustCreate(t, service, &oldInstance)
	newInstance := model.DatabaseInstance{Name: "new", Mode: "external", Host: "new.mysql.internal", Port: 3306, Status: "registered", AdminUsername: "admin", EncryptedAdmin: oldPassword}
	mustCreate(t, service, &newInstance)
	mustCreate(t, service, &model.DatabaseReplication{Source: Reference(newInstance.ID), Target: Reference(oldInstance.ID), Channel: "existing", Status: "running"})
	mustCreate(t, service, &model.DatabaseBinding{InstanceID: oldInstance.ID, ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE", DatabaseName: "old_ai", Username: "svc_cylism_ai"})
	request := Request{
		Kind: "provision", EnvironmentID: environment.ID, DatabaseInstanceID: newInstance.ID,
		NodeName: "worker", ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE",
		UseExistingDatabase: true, DatabaseName: "legacy_ai",
	}
	task, err := service.Queue(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if task.Target != Reference(newInstance.ID) {
		t.Fatalf("provision task targeted %s, want %s", task.Target, Reference(newInstance.ID))
	}
	plain, err := security.Decrypt(service.key, task.EncryptedInput)
	if err != nil {
		t.Fatal(err)
	}
	var input jobInput
	if err = json.Unmarshal([]byte(plain), &input); err != nil {
		t.Fatal(err)
	}
	if input.Provision == nil || input.Provision.DatabaseName != "legacy_ai" || !input.Provision.RequireExistingDatabase || input.Provision.UseExistingAccount || input.Provision.Username != "svc_cylism_ai" || input.Provision.Password == "" || input.Target.Host != newInstance.Host || input.Target.User != "admin" || input.Target.Password != "old-admin-password" {
		t.Fatalf("database provisioning was blocked or misconfigured for a replication source: %+v", input)
	}
	if err = service.store.DB().Transaction(func(tx *gorm.DB) error { return service.finalizeProvision(tx, task, input) }); err != nil {
		t.Fatal(err)
	}
	var binding model.DatabaseBinding
	if err = service.store.DB().Where("template_id = ?", template.ID).First(&binding).Error; err != nil {
		t.Fatal(err)
	}
	if binding.InstanceID != newInstance.ID || binding.DatabaseName != "legacy_ai" || binding.Username != "svc_cylism_ai" {
		t.Fatalf("existing template binding was not switched to the selected database: %+v", binding)
	}
}

func TestAdditionalBindingCanShareAnotherApplicationsDatabase(t *testing.T) {
	service, _ := testService(t)
	mustCreate(t, service, &model.DatabaseBinding{
		InstanceID: 1, ApplicationID: 2, TemplateID: 3, Prefix: "DATABASE", Role: model.DatabaseBindingPrimary,
		DatabaseName: "game_db", Username: "game_app", MigrationUsername: "game_migration",
	})
	for _, tc := range []struct {
		name, role, user, wantError string
		useExistingDatabase         bool
	}{
		{name: "independent reader", role: model.DatabaseBindingAdditional, user: "game_reader", useExistingDatabase: true},
		{name: "runtime account reused", role: model.DatabaseBindingAdditional, user: "game_app", useExistingDatabase: true, wantError: "请使用独立账号"},
		{name: "migration account reused", role: model.DatabaseBindingAdditional, user: "game_migration", useExistingDatabase: true, wantError: "请使用独立账号"},
		{name: "second application primary", role: model.DatabaseBindingPrimary, user: "game_reader", useExistingDatabase: true, wantError: "其他应用的主数据库"},
		{name: "attempt to initialize existing schema", role: model.DatabaseBindingAdditional, user: "game_reader", wantError: "请选择使用已有库"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := Request{
				ApplicationID: 4, TemplateID: 5, BindingRole: tc.role, Prefix: "GAME_DB",
				DatabaseName: "game_db", DatabaseUser: tc.user, AccessMode: "read_only",
				UseExistingDatabase: tc.useExistingDatabase, UseExistingAccount: tc.useExistingDatabase,
			}
			if req.UseExistingAccount {
				req.DatabasePassword = "reader-password"
			}
			_, err := service.provisionCredentials(service.store.DB(), &req, "game-admin", model.ApplicationDeploymentTemplate{ID: 5}, model.DatabaseBinding{}, 1)
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestFinalizeProvisionEncryptsPasswordAndWritesStandardVariables(t *testing.T) {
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
	secret, _ := security.Encrypt(service.key, `{"EXISTING_SECRET":"kept"}`)
	template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "testing", Enabled: true, Revision: 1, Spec: `{"image":"registry/app:1.0","config":{"LOG_LEVEL":"info"}}`, EncryptedSecrets: secret}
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
	input := jobInput{Provision: &provisionInput{ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE", DatabaseName: "cylism_ai", Username: "svc_cylism_ai", Password: "generated-secret", AppHost: "mysql.internal", AppPort: 3306}}
	if err := service.store.DB().Transaction(func(tx *gorm.DB) error { return service.finalizeProvision(tx, &task, input) }); err != nil {
		t.Fatal(err)
	}
	var saved model.ApplicationDeploymentTemplate
	if err := service.store.DB().First(&saved, template.ID).Error; err != nil {
		t.Fatal(err)
	}
	var spec application.ReleaseSpec
	if err := json.Unmarshal([]byte(saved.Spec), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Config["DATABASE_HOST"] != "mysql.internal" || spec.Config["DATABASE_PORT"] != "3306" || spec.Config["DATABASE_NAME"] != "cylism_ai" || spec.Config["DATABASE_USER"] != "svc_cylism_ai" || spec.Config["LOG_LEVEL"] != "info" {
		t.Fatalf("generated database connection was not merged into template: %+v", spec.Config)
	}
	values, err := security.Decrypt(service.key, saved.EncryptedSecrets)
	if err != nil || !strings.Contains(values, "\"DATABASE_PASSWORD\":\"generated-secret\"") || !strings.Contains(values, "\"EXISTING_SECRET\":\"kept\"") {
		t.Fatalf("template secret values were not preserved and encrypted: %s %v", values, err)
	}
	if strings.Contains(saved.Spec, "generated-secret") {
		t.Fatal("generated password leaked into the template JSON snapshot")
	}
	var binding model.DatabaseBinding
	if err := service.store.DB().Where("template_id = ?", template.ID).First(&binding).Error; err != nil {
		t.Fatal(err)
	}
	if binding.DatabaseName != "cylism_ai" || binding.Username != "svc_cylism_ai" || binding.Prefix != "DATABASE" {
		t.Fatalf("unexpected generated database binding: %+v", binding)
	}
	second := *input.Provision
	second.Prefix, second.Name, second.AccessMode = "GAME_DB_READ", "游戏查询", "read_only"
	second.DatabaseName, second.Username, second.Password = "game", "game_reader", "second-password"
	second.Tables = []string{"players"}
	apply := func(p provisionInput) error {
		return service.store.DB().Transaction(func(tx *gorm.DB) error {
			return service.finalizeProvision(tx, &task, jobInput{Provision: &p})
		})
	}
	if err := apply(second); err != nil {
		t.Fatal(err)
	}
	second.Password = "rotated-password"
	if err := apply(second); err != nil {
		t.Fatal(err)
	}
	bindings, err := service.store.ListDatabaseBindingsForTemplate(template.ID)
	if err != nil || len(bindings) != 2 || bindings[0].ID != binding.ID || bindings[1].Prefix != second.Prefix {
		t.Fatalf("two independent bindings expected: %+v %v", bindings, err)
	}
	if err := service.store.DB().First(&saved, template.ID).Error; err != nil {
		t.Fatal(err)
	}
	plain, err := security.Decrypt(service.key, saved.EncryptedSecrets)
	passwords := map[string]string{}
	if err != nil || json.Unmarshal([]byte(plain), &passwords) != nil || passwords["DATABASE_PASSWORD"] != "generated-secret" || passwords["GAME_DB_READ_PASSWORD"] != "rotated-password" {
		t.Fatal("updating a second binding changed credentials for the first")
	}

}

func TestFailedProvisionCanResumeWithTheSameEncryptedPassword(t *testing.T) {
	service, _ := testService(t)
	input, err := json.Marshal(jobInput{Provision: &provisionInput{ApplicationID: 2, TemplateID: 3, Prefix: "DATABASE", DatabaseName: "cylism_ai", Username: "svc_cylism_ai", Password: "same-generated-password"}})
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := security.Encrypt(service.key, string(input))
	if err != nil {
		t.Fatal(err)
	}
	task := model.DatabaseOperation{Kind: "provision", Status: "failed", LastError: "创建应用账号失败（MySQL 错误码 1227）", EncryptedInput: encrypted, Target: "instance:1"}
	if err = service.store.DB().Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	if err = service.store.DB().Create(&model.DatabaseOperationLock{Resource: task.Target, TaskID: task.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if err = service.Control(task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	resumed := readTask(t, service, task.ID)
	if resumed.Status != "queued" || resumed.LastError != "" {
		t.Fatalf("failed provisioning task did not return to queue: %+v", resumed)
	}
	plain, err := security.Decrypt(service.key, resumed.EncryptedInput)
	if err != nil {
		t.Fatal(err)
	}
	var restored jobInput
	if err = json.Unmarshal([]byte(plain), &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Provision == nil || !restored.Provision.ResumePartial || restored.Provision.Password != "same-generated-password" {
		t.Fatal("safe retry changed or lost the original generated password")
	}
}

func TestRejectsSecondStructureBindingBeforeIssuingCredentials(t *testing.T) {
	service, _ := testService(t)
	template := model.ApplicationDeploymentTemplate{ApplicationID: 1, Spec: `{}`}
	mustCreate(t, service, &template)
	designated := model.DatabaseBinding{TemplateID: template.ID, ApplicationID: 1, InstanceID: 1, Prefix: "DATABASE", Role: model.DatabaseBindingPrimary, MigrationUsername: "schema_editor"}
	mustCreate(t, service, &designated)
	tx := service.store.DB()
	if _, err := resolveBindingRole(tx, template.ID, model.DatabaseBinding{}, model.DatabaseBindingPrimary, true); err == nil {
		t.Fatal("a second migration account was accepted")
	}
	if _, err := resolveBindingRole(tx, template.ID, model.DatabaseBinding{}, model.DatabaseBindingAdditional, false); err != nil {
		t.Fatalf("runtime-only binding was rejected: %v", err)
	}
	if err := validateMigrationBindingChange(template, designated, designated.Prefix, "new_editor"); err != nil {
		t.Fatalf("replacing the designated migration account failed: %v", err)
	}
	template.Spec = `{"migration":{"enabled":true,"database_prefix":"DATABASE"}}`
	if err := validateMigrationBindingChange(template, designated, designated.Prefix, ""); err == nil {
		t.Fatal("an active structure binding lost its migration credentials")
	}
}

func TestExistingAccountAddsOnlyMissingRuntimeGrants(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := json.Marshal(jobScript)
	program := `import json, re, sys
source = json.loads(sys.stdin.readline())
exec(source[source.index('SYSTEM ='):source.index("kind = ''")])
class Rejected(Exception):
    pass
def require(condition, code):
    if not condition: raise Rejected(code)
grants = {"one": ['SELECT', 'INSERT', 'UPDATE'], "two": ['SELECT', 'INSERT']}
database = 'game_data'
mutations = []
admins = []
class Result:
    def __init__(self, rows): self.rows = rows
    def fetch_one(self): return self.rows[0] if self.rows else None
    def fetch_all(self): return self.rows
class Session:
    def __init__(self, user): self.user = user
    def close(self): pass
    def run_sql(self, sql, args=None):
        if sql.startswith('SELECT @@global.read_only'): return Result([(False,)])
        if sql.startswith('SHOW VARIABLES'): return Result([])
        if sql == 'SELECT CURRENT_USER()': return Result([('reader@10.%',)])
        if sql == 'SHOW GRANTS FOR CURRENT_USER':
            return Result([('GRANT ' + ', '.join(perms) + ' ON ' + chr(96) + database + chr(96) + '.' + chr(96) + table + chr(96) + ' TO reader',) for table, perms in grants.items()])
        if sql.startswith('USE '): return Result([])
        if 'information_schema' in sql: return Result([(True,)])
        if sql.startswith('SET SESSION'): return Result([])
        if sql.startswith('GRANT '):
            assert self.user == 'admin'
            assert sql == "GRANT UPDATE ON " + chr(96) + "game_data" + chr(96) + "." + chr(96) + "two" + chr(96) + " TO 'reader'@'10.%'"
            mutations.append(sql)
            grants['two'].append('UPDATE')
            return Result([])
        raise AssertionError(sql)
def connect(ep):
    if ep['user'] == 'admin': admins.append(True)
    return Session(ep['user'])
target = {'user': 'admin'}
value = {'application_id': 1, 'username': 'reader', 'password': 'password', 'database_name': database,
         'tables': ['one', 'two'], 'access_mode': 'read_write',
         'use_existing_account': True, 'require_existing_database': True, 'grant_missing_privileges': True}
added, revoked = provision_database(target, value)
assert added == 1 and revoked == 0
assert len(admins) == len(mutations) == 1
assert provision_database(target, value) == (0, 0)
assert len(admins) == len(mutations) == 1
grants['two'].remove('UPDATE')
for check_only in (False, True):
    try:
        provision_database({} if not check_only else target, dict(value, check_only=check_only))
        raise AssertionError('missing permissions were accepted')
    except Rejected as err:
        assert str(err) == 'provision_missing_privileges:UPDATE'
grants['two'].extend(['UPDATE', 'ALTER'])
try:
    provision_database(target, value)
    raise AssertionError('unexpected permission was accepted')
except Rejected as err:
    assert str(err) == 'provision_privileges_too_broad'
assert len(admins) == len(mutations) == 1
`
	cmd := exec.Command(python, "-c", program)
	cmd.Stdin = strings.NewReader(string(script))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("verification and additive grants: %v\n%s", err, output)
	}
}

func TestExistingAccountSyncsRuntimePermissionsByDiff(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := json.Marshal(jobScript)
	program := `import json, re, sys
source = json.loads(sys.stdin.readline())
exec(source[source.index('SYSTEM ='):source.index("kind = ''")])
class Rejected(Exception):
    pass
def require(condition, code):
    if not condition: raise Rejected(code)
database = 'game_data'
bt = chr(96)
tables = {'players', 'orders'}
grants = {'*': {'SELECT', 'INSERT', 'DELETE'}}
mutations = []
admin_connections = []
class Result:
    def __init__(self, rows): self.rows = rows
    def fetch_one(self): return self.rows[0] if self.rows else None
    def fetch_all(self): return self.rows
    def get_column_names(self): return []
class Session:
    def __init__(self, user): self.user = user
    def close(self): pass
    def run_sql(self, sql, args=None):
        if sql.startswith('SELECT @@global.read_only'): return Result([(False,)])
        if sql.startswith('SHOW VARIABLES WHERE'):
            return Result([('partial_revokes', 'ON'), ('lower_case_table_names', '0'), ('mandatory_roles', '')])
        if sql == "SHOW VARIABLES LIKE 'partial_revokes'": return Result([('partial_revokes', 'ON')])
        if sql == 'SELECT CURRENT_USER()': return Result([(self.user + '@10.%',)])
        if sql == 'SHOW GRANTS FOR CURRENT_USER':
            rows = [('GRANT USAGE ON *.* TO ' + self.user,)]
            order = ['SELECT', 'INSERT', 'UPDATE', 'DELETE', 'CREATE']
            for scope, perms in grants.items():
                names = [name for name in order if name in perms]
                target = bt + database + bt + '.*' if scope == '*' else bt + database + bt + '.' + bt + scope + bt
                rows.append(('GRANT ' + ', '.join(names) + ' ON ' + target + ' TO ' + self.user,))
            return Result(rows)
        if sql.startswith('SELECT TABLE_NAME'):
            return Result([(args[1],)] if args[1] in tables else [])
        if sql.startswith('USE '): return Result([])
        if sql.startswith('SELECT SCHEMA_NAME'): return Result([(database,)])
        if sql.startswith('SET SESSION'): return Result([])
        if sql.startswith('REVOKE '):
            assert self.user == 'admin'
            mutations.append(sql)
            match = re.fullmatch(r"REVOKE (.+) ON (?:\x60game_data\x60\.\x60([^\x60]+)\x60|\x60game_data\x60\.\*) FROM 'reader'@'10\.%'", sql)
            assert match, sql
            privileges = set(match.group(1).split(', '))
            scope = match.group(2) or '*'
            grants[scope] -= privileges
            if not grants[scope]: del grants[scope]
            return Result([])
        if sql.startswith('GRANT '):
            assert self.user == 'admin'
            mutations.append(sql)
            match = re.fullmatch(r"GRANT (.+) ON (?:\x60game_data\x60\.\x60([^\x60]+)\x60|\x60game_data\x60\.\*) TO 'reader'@'10\.%'", sql)
            assert match, sql
            privileges = set(match.group(1).split(', '))
            scope = match.group(2) or '*'
            grants.setdefault(scope, set()).update(privileges)
            return Result([])
        raise AssertionError(sql)
def connect(ep):
    if ep['user'] == 'admin':
        admin_connections.append(True)
        assert ep.get('password') == 'admin-password'
    else:
        assert ep['user'] == 'reader' and ep['password'] == 'reader-password'
    return Session(ep['user'])
target = {'user': 'admin', 'password': 'admin-password'}
value = {'application_id': 1, 'username': 'reader', 'password': 'reader-password', 'database_name': database,
         'tables': ['players', 'orders'], 'access_scope': 'tables', 'privileges': ['SELECT', 'DELETE'],
         'use_existing_account': True, 'use_existing_database': True, 'require_existing_database': True,
         'sync_permissions': True}
added, revoked = provision_database(target, value)
assert (added, revoked) == (4, 3), (added, revoked, grants)
assert len(admin_connections) == 1
assert set(grants) == {'players', 'orders'}
assert grants['players'] == {'SELECT', 'DELETE'} and grants['orders'] == {'SELECT', 'DELETE'}
assert "REVOKE SELECT, INSERT, DELETE ON " + bt + "game_data" + bt + ".* FROM 'reader'@'10.%'" in mutations
assert "GRANT SELECT, DELETE ON " + bt + "game_data" + bt + "." + bt + "players" + bt + " TO 'reader'@'10.%'" in mutations
assert "GRANT SELECT, DELETE ON " + bt + "game_data" + bt + "." + bt + "orders" + bt + " TO 'reader'@'10.%'" in mutations
assert len(mutations) == 3
assert provision_database(target, value) == (0, 0)
assert len(admin_connections) == 1
value = dict(value, tables=[], access_scope='database', privileges=['SELECT', 'UPDATE'])
added, revoked = provision_database(target, value)
assert (added, revoked) == (2, 4), (added, revoked, grants)
assert set(grants) == {'*'} and grants['*'] == {'SELECT', 'UPDATE'}
grants.clear()
grants['*'] = {'SELECT', 'CREATE'}
try:
    provision_database(target, value)
    raise AssertionError('DDL grant was accepted during sync')
except Rejected as err:
    assert str(err) == 'provision_privileges_too_broad'
`
	cmd := exec.Command(python, "-c", program)
	cmd.Stdin = strings.NewReader(string(script))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("permission diff sync: %v\n%s", err, output)
	}
}
