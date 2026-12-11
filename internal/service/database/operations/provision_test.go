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
script=json.loads(sys.stdin.readline()); request=json.loads(sys.stdin.readline()); queries=[]
class Result:
 def fetch_one(self): return None
 def fetch_all(self): return []
 def get_column_names(self): return []
class Session:
 def run_sql(self,sql,args=None): queries.append((sql,args)); return Result()
 def close(self): pass
class Shell:
 def open_session(self,options): return Session()
shell=Shell(); sys.modules['mysqlsh']=types.SimpleNamespace(globals=types.SimpleNamespace(shell=shell,util=object()))
original_open=builtins.open
def fake_open(path,*args,**kwargs):
 if path=='/run/task/input.json': return io.StringIO(json.dumps(request))
 return original_open(path,*args,**kwargs)
builtins.open=fake_open; os.environ['CYLISM_PHASE']='0'
exec(compile(script,'job.py','exec'))
sql=[statement for statement,_ in queries]
assert any(statement.startswith('CREATE DATABASE '+chr(96)+'cylism_ai'+chr(96)) for statement in sql)
assert any(statement.startswith("CREATE USER 'svc_cylism_ai'@'%'") for statement in sql)
grant=next(statement for statement in sql if statement.startswith('GRANT '))
assert ' ON '+chr(96)+'cylism_ai'+chr(96)+'.* TO ' in grant and 'ALL PRIVILEGES' not in grant
os.write(_event_fd,b'verified')
`
	command := exec.Command(python, "-c", program)
	command.Stdin = strings.NewReader(string(script) + "\n" + string(input) + "\n")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "verified") {
		t.Fatalf("provision script failed: %v\n%s", err, output)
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
 def fetch_one(self): return None
 def fetch_all(self): return []
 def get_column_names(self): return []
class Session:
 def run_sql(self,sql,args=None): queries.append((sql,args)); return Result()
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
script=json.loads(sys.stdin.readline()); request=json.loads(sys.stdin.readline()); queries=[]; selected_schemas=[]
class Result:
 def __init__(self,row=None): self.row=row
 def fetch_one(self): return self.row
 def fetch_all(self): return []
 def get_column_names(self): return []
class Session:
 def run_sql(self,sql,args=None):
  queries.append(sql)
  if 'SCHEMA_NAME' in sql: return Result(('legacy_ai',))
  return Result()
 def set_current_schema(self,name): selected_schemas.append(name)
 def close(self): pass
class Shell:
 def open_session(self,options): return Session()
shell=Shell(); sys.modules['mysqlsh']=types.SimpleNamespace(globals=types.SimpleNamespace(shell=shell,util=object()))
original_open=builtins.open
def fake_open(path,*args,**kwargs):
 if path=='/run/task/input.json': return io.StringIO(json.dumps(request))
 return original_open(path,*args,**kwargs)
builtins.open=fake_open; os.environ['CYLISM_PHASE']='0'
exec(compile(script,'job.py','exec'))
assert 'legacy_ai' in selected_schemas
assert not any(statement.startswith('CREATE USER') or statement.startswith('GRANT ') for statement in queries)
os.write(_event_fd,b'account-verified')
`
	command := exec.Command(python, "-c", program)
	command.Stdin = strings.NewReader(string(script) + "\n" + string(input) + "\n")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "account-verified") {
		t.Fatalf("existing business account validation failed: %v\n%s", err, output)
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
	if err := service.store.DB().Create(&model.EnvironmentDatabaseBinding{EnvironmentID: environment.ID, InstanceID: instance.ID}).Error; err != nil {
		t.Fatal(err)
	}
	task, err := service.Queue(context.Background(), Request{Kind: "provision", EnvironmentID: environment.ID, NodeName: "worker", ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE"})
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

func TestQueueProvisionCanTargetAnExistingDatabaseOnAnotherInstance(t *testing.T) {
	service, _ := testService(t)
	cluster := model.Cluster{Name: "apps", Status: "ready", Distribution: "k3s"}
	mustCreate(t, service, &cluster)
	project := model.Project{Name: "Personal", Slug: "personal", OwnerID: 1}
	mustCreate(t, service, &project)
	environment := model.Environment{ProjectID: project.ID, ClusterID: cluster.ID, Name: "testing", Namespace: "personal-testing"}
	mustCreate(t, service, &environment)
	app := model.Application{Name: "cylism-ai", ProjectID: project.ID, EnvironmentID: environment.ID}
	mustCreate(t, service, &app)
	template := model.ApplicationDeploymentTemplate{ApplicationID: app.ID, Name: "testing", Enabled: true, Revision: 3, Spec: `{"image":"registry/app:1.0","config":{"DATABASE_NAME":"old_ai"}}`}
	mustCreate(t, service, &template)
	oldPassword, _ := security.Encrypt(service.key, "old-admin-password")
	oldInstance := model.DatabaseInstance{Name: "old", Mode: "external", Host: "old.mysql.internal", Port: 3306, AdminUsername: "admin", EncryptedAdmin: oldPassword, Status: "registered"}
	mustCreate(t, service, &oldInstance)
	newInstance := model.DatabaseInstance{Name: "new", Mode: "external", Host: "new.mysql.internal", Port: 3306, Status: "registered"}
	mustCreate(t, service, &newInstance)
	mustCreate(t, service, &model.EnvironmentDatabaseBinding{EnvironmentID: environment.ID, InstanceID: oldInstance.ID})
	mustCreate(t, service, &model.DatabaseBinding{InstanceID: oldInstance.ID, ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE", DatabaseName: "old_ai", Username: "svc_cylism_ai"})
	task, err := service.Queue(context.Background(), Request{
		Kind: "provision", EnvironmentID: environment.ID, DatabaseInstanceID: newInstance.ID,
		NodeName: "worker", ApplicationID: app.ID, TemplateID: template.ID, Prefix: "DATABASE",
		UseExistingDatabase: true, DatabaseName: "legacy_ai", UseExistingAccount: true,
		DatabaseUser: "legacy_user", DatabasePassword: "legacy-account-password",
	})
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
	if input.Provision == nil || input.Provision.DatabaseName != "legacy_ai" || !input.Provision.RequireExistingDatabase || !input.Provision.UseExistingAccount || input.Provision.Username != "legacy_user" || input.Provision.Password != "legacy-account-password" || input.Target.Host != newInstance.Host || input.Target.User != "" || input.Target.Password != "" {
		t.Fatalf("existing-database binding was not prepared against the selected instance: %+v", input)
	}
	if strings.Contains(task.Spec, "legacy-account-password") {
		t.Fatal("existing business-account password leaked into the task specification")
	}
	if err = service.store.DB().Transaction(func(tx *gorm.DB) error { return service.finalizeProvision(tx, task, input) }); err != nil {
		t.Fatal(err)
	}
	var binding model.DatabaseBinding
	if err = service.store.DB().Where("template_id = ?", template.ID).First(&binding).Error; err != nil {
		t.Fatal(err)
	}
	if binding.InstanceID != newInstance.ID || binding.DatabaseName != "legacy_ai" || binding.Username != "legacy_user" {
		t.Fatalf("existing template binding was not switched to the selected database: %+v", binding)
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
