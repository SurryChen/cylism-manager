# Invoked by mysqlsh, with credentials read only from the mounted task Secret.
# MySQL Shell can embed credentials in errors. Discard its raw output at the OS
# descriptor level and emit only our allowlisted machine-readable events.
import os, sys, json, time, shutil, threading, re
from pathlib import Path
_event_fd = os.dup(1)
_null = os.open(os.devnull, os.O_WRONLY)
os.dup2(_null, 1)
os.dup2(_null, 2)
import mysqlsh
shell = mysqlsh.globals.shell
util = mysqlsh.globals.util

def emit(value):
    os.write(_event_fd, ('CYLISM_EVENT:' + json.dumps(value, ensure_ascii=True) + '\n').encode())

class Rejected(Exception):
    def __init__(self, code): self.code = code

def require(condition, code):
    if not condition: raise Rejected(code)

def connect(ep):
    return shell.open_session({'scheme': 'mysql', 'host': ep['host'], 'port': ep['port'], 'user': ep['user'], 'password': ep['password'], 'ssl-mode': 'REQUIRED'})

def global_connect(ep):
    shell.connect({'scheme': 'mysql', 'host': ep['host'], 'port': ep['port'], 'user': ep['user'], 'password': ep['password'], 'ssl-mode': 'REQUIRED'})
    return mysqlsh.globals.session

SYSTEM = ['mysql', 'sys', 'information_schema', 'performance_schema']
def schemas(session):
    return [row[0] for row in session.run_sql('SHOW DATABASES').fetch_all() if row[0].lower() not in SYSTEM]

def scalar(session, query): return session.run_sql(query).fetch_one()[0]

def use_database(session, database):
    session.run_sql('USE `' + database.replace('`', '``') + '`')

def objects(session, selected):
    queries = {
        'tables': 'SELECT TABLE_NAME, TABLE_TYPE FROM information_schema.TABLES WHERE TABLE_SCHEMA=? ORDER BY TABLE_NAME',
        'routines': 'SELECT ROUTINE_NAME, ROUTINE_TYPE FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=? ORDER BY ROUTINE_NAME, ROUTINE_TYPE',
        'triggers': 'SELECT TRIGGER_NAME FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=? ORDER BY TRIGGER_NAME',
        'events': 'SELECT EVENT_NAME FROM information_schema.EVENTS WHERE EVENT_SCHEMA=? ORDER BY EVENT_NAME',
    }
    return {schema: {kind: [list(row) for row in session.run_sql(query, [schema]).fetch_all()] for kind, query in queries.items()} for schema in selected}

def replica(session, channel):
    return next((row for row in replica_channels(session) if row.get('Channel_Name', '') == channel), None)

def replica_channels(session):
    result = session.run_sql('SHOW REPLICA STATUS')
    return [dict(zip(result.get_column_names(), row)) for row in result.fetch_all()]

def replication_observation(session, row):
    # No source credentials or raw SQL/error messages may enter task results.
    return {'channel': row.get('Channel_Name', ''),
            'io_running': row.get('Replica_IO_Running') == 'Yes',
            'sql_running': row.get('Replica_SQL_Running') == 'Yes',
            'lag_seconds': row.get('Seconds_Behind_Source'),
            'io_errno': int(row.get('Last_IO_Errno') or 0),
            'sql_errno': int(row.get('Last_SQL_Errno') or 0),
            'read_only': bool(scalar(session, 'SELECT @@global.read_only')),
            'super_read_only': bool(scalar(session, 'SELECT @@global.super_read_only')),
            'schemas': row.get('Replicate_Do_DB', ''),
            'tables': row.get('Replicate_Wild_Do_Table', '')}

def discover_replication(source, target):
    global stage
    stage = 'source_identity'
    source_uuid = str(scalar(source, 'SELECT @@server_uuid'))
    stage = 'target_identity'
    require(source_uuid != str(scalar(target, 'SELECT @@server_uuid')), 'same_server')
    stage = 'target_channels'
    rows = replica_channels(target)
    require(bool(rows), 'replication_missing')
    # The platform currently models one upstream channel per target. Never
    # silently adopt one channel of a multi-source replica.
    require(len(rows) == 1, 'replication_multiple_channels')
    row = rows[0]
    require(str(row.get('Source_UUID', '')).lower() == source_uuid.lower(), 'replication_source_mismatch')
    stage = 'target_observation'
    result = replication_observation(target, row)
    result['source_verified'] = True
    return result

def progress():
    while not done.wait(15):
        total = sum(p.stat().st_size for p in Path('/work/dump').rglob('*') if p.is_file()) if Path('/work/dump').exists() else 0
        emit({'progress_bytes': total})

def quote_literal(value):
    # NO_BACKSLASH_ESCAPES is set for the control session below.
    return "'" + value.replace("'", "''") + "'"

RUNTIME_PRIVILEGES = ('SELECT', 'INSERT', 'UPDATE', 'DELETE')
MIGRATION_PRIVILEGES = ('CREATE', 'ALTER', 'DROP', 'INDEX', 'REFERENCES')
SCHEMA_GRANT = re.compile(r'^(GRANT|REVOKE) ([A-Z ,_]+) ON (\*|`(?:[^`]|``)+`)\.\* (?:TO|FROM) ')
ROLE_ACCOUNT = r"`(?:[^`]|``)*`@`(?:[^`]|``)*`"

def schema_grant_matches(pattern, database, literal):
    expression = []
    chars = iter(pattern)
    for char in chars:
        if char == '\\':
            expression.append(re.escape(next(chars, char)))
        elif not literal and char in '%_':
            expression.append('.*' if char == '%' else '.')
        else:
            expression.append(re.escape(char))
    return re.fullmatch(''.join(expression), database) is not None

def missing_schema_privileges(session, database, required):
    variables = dict(session.run_sql(
        "SHOW VARIABLES WHERE Variable_name IN ('partial_revokes', 'lower_case_table_names')"
    ).fetch_all())
    partial_revokes = variables.get('partial_revokes') == 'ON'
    case_insensitive = variables.get('lower_case_table_names', '0') != '0'
    if case_insensitive:
        database = database.lower()

    query = 'SHOW GRANTS FOR CURRENT_USER'
    if not str(scalar(session, 'SELECT VERSION()')).startswith('5.'):
        roles = str(scalar(session, 'SELECT CURRENT_ROLE()'))
        if roles != 'NONE':
            require(re.fullmatch(ROLE_ACCOUNT + '(?:, *' + ROLE_ACCOUNT + ')*', roles) is not None,
                    'provision_unverified_roles')
            query += ' USING ' + roles

    global_grants, global_revokes = set(), set()
    schema_grants = {}
    for row in session.run_sql(query).fetch_all():
        match = SCHEMA_GRANT.match(row[0])
        if not match:
            continue
        action, names, scope = match.groups()
        privileges = set(required) if names in ('ALL', 'ALL PRIVILEGES') else set(names.split(', '))
        if scope == '*':
            if action == 'GRANT':
                global_grants.update(privileges)
            continue
        pattern = scope[1:-1].replace('``', '`')
        if case_insensitive:
            pattern = pattern.lower()
        if not schema_grant_matches(pattern, database, partial_revokes or action == 'REVOKE'):
            continue
        if action == 'REVOKE':
            global_revokes.update(privileges)
        else:
            schema_grants.setdefault(pattern, set()).update(privileges)

    # MySQL can choose the first matching database-level grant when schema
    # patterns overlap. Count only privileges available in every matching grant.
    scoped = set.intersection(*schema_grants.values()) if schema_grants else set()
    effective = (global_grants - global_revokes) | scoped
    return [name for name in required if name not in effective]

def check_provision_writable(session):
    require(not scalar(session, 'SELECT @@global.read_only OR @@global.super_read_only'),
            'provision_target_read_only')

def runtime_privileges(value):
    if value.get('privileges'):
        selected = value.get('privileges')
        require(isinstance(selected, list) and len(selected) > 0, 'provision_privileges_invalid')
        require(all(isinstance(item, str) and item in RUNTIME_PRIVILEGES for item in selected),
                'provision_privileges_invalid')
        return tuple(item for item in RUNTIME_PRIVILEGES if item in set(selected))
    mode = value.get('access_mode') or ''
    if mode == 'read_only':
        return ('SELECT',)
    if not mode:
        return RUNTIME_PRIVILEGES
    if mode != 'read_write':
        raise Rejected('provision_privileges_invalid')
    return ('SELECT', 'INSERT', 'UPDATE') + (('DELETE',) if value.get('allow_delete') else ())

def scoped_runtime(value):
    return bool(value.get('access_mode') or value.get('privileges') or value.get('access_scope'))

def runtime_read_only(value):
    if value.get('access_mode') == 'read_only':
        return True
    credentials = value.get('privileges')
    return bool(credentials) and set(credentials) == {'SELECT'}

def runtime_tables(value):
    tables = value.get('tables') or []
    scope = value.get('access_scope') or ('tables' if tables else 'database')
    require(scope in ('database', 'tables') and (scope == 'tables') == bool(tables),
            'provision_scope_invalid')
    return tables

def validate_provision_tables(session, database, tables):
    for table in tables:
        exists = session.run_sql('SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?', [database, table]).fetch_one()
        require(bool(exists), 'provision_table_missing')

DIRECT_GRANT = re.compile(r'^GRANT (.+?) ON (?:TABLE )?(\*|`(?:[^`]|``)+`)\.(\*|`(?:[^`]|``)+`) TO ')
SAFE_IDENTIFIER = re.compile(r'[A-Za-z][A-Za-z0-9_]{0,63}', re.ASCII)

def inspect_runtime_grants(session, database, allowed_privileges):
    variables = dict(session.run_sql(
        "SHOW VARIABLES WHERE Variable_name IN ('partial_revokes', 'lower_case_table_names', 'mandatory_roles')"
    ).fetch_all())
    require(not variables.get('mandatory_roles', '').strip(), 'provision_unverified_roles')
    literal = variables.get('partial_revokes') == 'ON'
    fold = str.lower if variables.get('lower_case_table_names', '0') != '0' else lambda value: value
    grants = {}
    for (grant,) in session.run_sql('SHOW GRANTS FOR CURRENT_USER').fetch_all():
        match = DIRECT_GRANT.match(grant)
        require(match is not None, 'provision_unverified_roles' if ' ON ' not in grant else 'provision_privileges_too_broad')
        names, schema, table = match.groups()
        if names == 'USAGE' and schema == table == '*' and ' WITH ' not in grant:
            continue
        require(' WITH GRANT OPTION' not in grant and ' WITH ADMIN OPTION' not in grant, 'provision_privileges_too_broad')
        privileges = names.split(', ')
        require(all(name in allowed_privileges for name in privileges), 'provision_privileges_too_broad')
        # Database-level grants treat underscores as wildcards unless escaped
        # or partial_revokes is enabled. A table qualifier is always literal.
        schema = schema[1:-1]
        if table == '*' and not literal:
            require(re.search(r'(?<!\\)[%_]', schema) is None, 'provision_privileges_too_broad')
            schema = schema.replace('\\_', '_').replace('\\%', '%')
        require(fold(schema) == fold(database), 'provision_privileges_too_broad')
        if table == '*':
            scope, table_name = '*', None
        else:
            table_name = table[1:-1].replace('``', '`')
            scope = fold(table_name)
        entry = grants.get(scope)
        if entry is None:
            grants[scope] = {'table': table_name, 'privileges': set(privileges)}
        else:
            entry['privileges'].update(privileges)
    return grants, fold

def desired_runtime_grants(tables, required, fold):
    desired = {}
    if tables:
        for table in tables:
            desired[fold(table)] = {'table': table, 'privileges': set(required)}
    else:
        desired['*'] = {'table': None, 'privileges': set(required)}
    return desired

def runtime_grant_changes(current, desired, required):
    grants, revokes = {}, {}
    for scope, entry in current.items():
        target = desired.get(scope)
        extra = entry['privileges'] - (target['privileges'] if target else set())
        if extra:
            revokes[scope] = {'table': entry['table'],
                              'privileges': [name for name in RUNTIME_PRIVILEGES if name in extra]}
    for scope, target in desired.items():
        have = current.get(scope, {}).get('privileges', set())
        missing = target['privileges'] - have
        if missing:
            grants[scope] = {'table': target['table'],
                             'privileges': [name for name in required if name in missing]}
    return grants, revokes

def missing_scoped_privileges(session, database, tables, required):
    current, fold = inspect_runtime_grants(session, database, set(RUNTIME_PRIVILEGES) | set(required))
    desired = desired_runtime_grants(tables, required, fold)
    for scope, entry in current.items():
        require(scope in desired and entry['privileges'] <= desired[scope]['privileges'],
                'provision_privileges_too_broad')
    missing = {}
    for scope, target in desired.items():
        privileges = [name for name in required if name not in current.get(scope, {}).get('privileges', set())]
        if privileges:
            missing[target['table'] if target['table'] is not None else '*'] = privileges
    return missing

def inspect_runtime_account_for_sync(target, value):
    global stage
    app_id = str(value['application_id'])
    stage = 'provision_verify_account@' + app_id
    required = runtime_privileges(value)
    tables = runtime_tables(value)
    session = connect(dict(target, user=value['username'], password=value['password']))
    try:
        stage = 'provision_check_writable@' + app_id
        if not runtime_read_only(value):
            check_provision_writable(session)
        stage = 'provision_check_privileges@' + app_id
        current, fold = inspect_runtime_grants(session, value['database_name'], RUNTIME_PRIVILEGES)
        matched_user, _, account_host = str(scalar(session, 'SELECT CURRENT_USER()')).partition('@')
        require(matched_user == value['username'] and bool(account_host), 'provision_account_host_mismatch')
        desired = desired_runtime_grants(tables, required, fold)
        grants, revokes = runtime_grant_changes(current, desired, required)
        return account_host, grants, revokes
    finally:
        session.close()

def require_complete_grants(missing):
    privileges = sorted({name for scope in missing.values() for name in scope})
    require(not privileges, 'provision_missing_privileges:' + ','.join(privileges))

def verify_provision_account(target, value, migration=False, creating=False, allow_missing=False):
    global stage
    app_id = str(value['application_id'])
    stage = 'provision_verify_account@' + app_id
    username, password = (value['migration_username'], value['migration_password']) if migration else (value['username'], value['password'])
    session = connect(dict(target, user=username, password=password))
    try:
        stage = 'provision_check_writable@' + app_id
        if migration or not runtime_read_only(value):
            check_provision_writable(session)
        stage = 'provision_check_privileges@' + app_id
        database = value['database_name']
        tables = [] if migration else value.get('tables') or []
        required = RUNTIME_PRIVILEGES + MIGRATION_PRIVILEGES if migration else runtime_privileges(value)
        missing = {}
        account_host = ''
        if migration or scoped_runtime(value):
            if creating:
                require(scalar(session, 'SELECT CURRENT_USER()') == username + '@%',
                        'provision_account_host_mismatch')
            missing = missing_scoped_privileges(session, database, tables, required)
            if missing and allow_missing:
                matched_user, _, account_host = str(scalar(session, 'SELECT CURRENT_USER()')).partition('@')
                require(matched_user == username and bool(account_host), 'provision_account_host_mismatch')
            elif not creating:
                require_complete_grants(missing)
        else:
            if value.get('check_migration_privileges'):
                required += MIGRATION_PRIVILEGES
            missing = missing_schema_privileges(session, database, required)
            require(not missing, 'provision_missing_privileges:' + ','.join(missing))
        if not creating and not missing:
            stage = 'provision_select_database@' + app_id
            use_database(session, database)
            stage = 'provision_check_tables@' + app_id
            validate_provision_tables(session, database, tables)
        return account_host, missing
    finally:
        session.close()

def grant_provision_account(admin, target, value, migration=False):
    global stage
    app_id = str(value['application_id'])
    database = value['database_name']
    username, password = (value['migration_username'], value['migration_password']) if migration else (value['username'], value['password'])
    stage = 'provision_check_existing@' + app_id
    account_exists = bool(admin.run_sql("SELECT User FROM mysql.user WHERE User=? AND Host='%'",
                                        [username]).fetch_one())
    account = quote_literal(username) + "@'%'"
    if account_exists:
        if migration or scoped_runtime(value):
            verify_provision_account(target, value, migration=migration, creating=True)
        else:
            stage = 'provision_verify_account@' + app_id
            connect(dict(target, user=username, password=password)).close()
    else:
        stage = 'provision_create_user@' + app_id
        admin.run_sql('CREATE USER ' + account + ' IDENTIFIED BY ' + quote_literal(password))
    stage = 'provision_grant@' + app_id
    if migration:
        privileges = RUNTIME_PRIVILEGES + MIGRATION_PRIVILEGES
    elif scoped_runtime(value):
        privileges = runtime_privileges(value)
    else:
        privileges = RUNTIME_PRIVILEGES + MIGRATION_PRIVILEGES + ('CREATE TEMPORARY TABLES', 'LOCK TABLES', 'EXECUTE', 'CREATE VIEW', 'SHOW VIEW', 'TRIGGER', 'EVENT', 'CREATE ROUTINE', 'ALTER ROUTINE')
    tables = [] if migration else value.get('tables') or []
    grant_scopes(admin, database, account, dict.fromkeys(tables or ['*'], privileges),
                 exact=bool(migration or scoped_runtime(value) or value.get('binding_role') == 'primary'))
    if migration or scoped_runtime(value) or value.get('binding_role') == 'primary':
        verify_provision_account(target, value, migration=migration)

def grant_scopes(admin, database, account, grants, exact=True):
    schema = database
    if exact and '*' in grants:
        partial_revokes = dict(admin.run_sql("SHOW VARIABLES LIKE 'partial_revokes'").fetch_all()).get('partial_revokes')
        if partial_revokes != 'ON':
            schema = database.replace('_', chr(92) + '_')
    for table, privileges in grants.items():
        scope = '`' + schema + '`.*' if table == '*' else '`' + database + '`.`' + table + '`'
        admin.run_sql('GRANT ' + ', '.join(privileges) + ' ON ' + scope + ' TO ' + account)

def revoke_scopes(admin, database, account, revokes):
    schema = database
    if '*' in revokes:
        partial_revokes = dict(admin.run_sql("SHOW VARIABLES LIKE 'partial_revokes'").fetch_all()).get('partial_revokes')
        if partial_revokes != 'ON':
            schema = database.replace('_', chr(92) + '_')
    for entry in revokes.values():
        if entry['table'] is None:
            scope = '`' + schema + '`.*'
        else:
            scope = '`' + database + '`.`' + entry['table'].replace('`', '``') + '`'
        admin.run_sql('REVOKE ' + ', '.join(entry['privileges']) + ' ON ' + scope + ' FROM ' + account)

def provision_database(target, value):
    global stage
    app_id = str(value['application_id'])
    database = value['database_name']
    require(SAFE_IDENTIFIER.fullmatch(database) and database.lower() not in SYSTEM, 'database_name_invalid')
    for username in (value['username'], value.get('migration_username') or value['username']):
        require(SAFE_IDENTIFIER.fullmatch(username) and len(username) <= 32, 'database_user_invalid')
    tables = runtime_tables(value)
    require(all(SAFE_IDENTIFIER.fullmatch(table) for table in tables), 'provision_table_missing')
    has_migration = bool(value.get('migration_username'))
    account_host, missing, grant_diff, revoke_diff = '', {}, {}, {}
    if value.get('use_existing_account'):
        if value.get('sync_permissions') and not value.get('check_only') and bool(target.get('user')):
            account_host, grant_diff, revoke_diff = inspect_runtime_account_for_sync(target, value)
        else:
            can_grant = not value.get('check_only') and value.get('grant_missing_privileges') and bool(target.get('user'))
            account_host, missing = verify_provision_account(target, value, allow_missing=can_grant)
    if has_migration and value.get('use_existing_migration_account'):
        verify_provision_account(target, value, migration=True)
    if value.get('check_only') or (value.get('use_existing_account') and not missing and not grant_diff and not revoke_diff and
            (not has_migration or value.get('use_existing_migration_account'))):
        return 0, 0
    stage = 'provision_admin_connect@' + app_id
    admin = connect(target)
    try:
        stage = 'provision_check_writable@' + app_id
        check_provision_writable(admin)
        stage = 'provision_check_existing@' + app_id
        schema_exists = bool(admin.run_sql('SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME=?', [database]).fetch_one())
        require(schema_exists or not value.get('require_existing_database'), 'database_missing')
        if scoped_runtime(value) and schema_exists and not value.get('require_existing_database'):
            require(value.get('resume_partial'), 'database_exists_confirm_existing')
        if tables:
            stage = 'provision_check_tables@' + app_id
            validate_provision_tables(admin, database, tables)
        if scoped_runtime(value) or has_migration or value.get('binding_role') == 'primary':
            admin.run_sql("SET SESSION sql_mode = 'NO_BACKSLASH_ESCAPES'")
        if not schema_exists:
            stage = 'provision_create_database@' + app_id
            admin.run_sql('CREATE DATABASE `' + database + '` CHARACTER SET utf8mb4')
        if not value.get('use_existing_account'):
            grant_provision_account(admin, target, value)
        if has_migration and not value.get('use_existing_migration_account'):
            grant_provision_account(admin, target, value, migration=True)
        added, removed = 0, 0
        account = quote_literal(value['username']) + '@' + quote_literal(account_host)
        if revoke_diff:
            stage = 'provision_revoke@' + app_id
            revoke_scopes(admin, database, account, revoke_diff)
            removed = sum(len(entry['privileges']) for entry in revoke_diff.values())
        if missing:
            stage = 'provision_grant@' + app_id
            grant_scopes(admin, database, account, missing)
            added += sum(len(privileges) for privileges in missing.values())
        if grant_diff:
            stage = 'provision_grant@' + app_id
            grant_map = {('*' if entry['table'] is None else entry['table']): entry['privileges']
                         for entry in grant_diff.values()}
            grant_scopes(admin, database, account, grant_map)
            added += sum(len(entry['privileges']) for entry in grant_diff.values())
        if missing or grant_diff or revoke_diff:
            verify_provision_account(target, value)
        return added, removed
    finally:
        admin.close()

kind = ''
stage = 'initialization'
try:
    req = json.load(open('/run/task/input.json'))
    phase = int(os.environ['CYLISM_PHASE'])
    kind = req['kind']
    channel = req['channel']
    dump = '/work/dump'
    done = threading.Event()
    threading.Thread(target=progress, daemon=True).start()
    if phase == -1:
        # Cancellation audits only observe; no STOP/START or promotion.
        session = connect(req['target'])
        row = replica(session, channel)
        emit({'result': {'channel_present': row is not None, 'io_running': bool(row and row['Replica_IO_Running'] == 'Yes'), 'sql_running': bool(row and row['Replica_SQL_Running'] == 'Yes')}})
    elif kind == 'inspect':
        session = connect(req['source'])
        emit({'result': {'version': str(scalar(session, 'SELECT VERSION()')), 'schemas': schemas(session), 'read_only': bool(scalar(session, 'SELECT @@global.read_only'))}})
    elif kind == 'switch':
        for conn in req['connections']:
            ep = dict(req['target'], user=conn['username'], password=conn['password'])
            session = connect(ep)
            try:
                use_database(session, conn['database'])
                session.run_sql('SELECT 1').fetch_one()
            finally:
                session.close()
    elif kind == 'provision':
        values = req.get('provisions') or [req['provision']]
        results = []
        for value in values:
            added, revoked = provision_database(req['target'], value)
            results.append({'application_id': value['application_id'], 'database_name': value['database_name'],
                            'username': value['username'], 'runtime_grants_added': added,
                            'runtime_grants_revoked': revoked})
        emit({'result': {'applications': results}})
    elif kind == 'replication_discover':
        stage = 'source_connect'
        source = connect(req['source'])
        stage = 'target_connect'
        target = connect(req['target'])
        emit({'result': discover_replication(source, target)})
    elif kind in ('detach', 'replication_check'):
        session = connect(req['target'])
        row = replica(session, channel)
        if kind == 'detach':
            if row:
                session.run_sql("SET SESSION sql_mode = 'NO_BACKSLASH_ESCAPES'")
                session.run_sql('STOP REPLICA FOR CHANNEL ' + quote_literal(channel))
                session.run_sql('RESET REPLICA ALL FOR CHANNEL ' + quote_literal(channel))
            # No automatic promotion: detach leaves super_read_only in place.
        else:
            require(row is not None, 'replication_missing')
            emit({'result': replication_observation(session, row)})
    elif kind in ('migrate', 'replicate'):
        if phase == 0:
            source = connect(req['source']); target = connect(req['target'])
            require(scalar(source, 'SELECT @@server_uuid') != scalar(target, 'SELECT @@server_uuid'), 'same_server')
            # Start with MySQL 8.0/8.4, same major series to avoid silent
            # incompatible SQL downgrades. Broader version support needs a
            # separate compatibility check rather than ignoreVersion=true.
            sv = str(scalar(source, 'SELECT VERSION()')).split('.')[:2]
            tv = str(scalar(target, 'SELECT VERSION()')).split('.')[:2]
            require(sv == tv and sv in (['8','0'], ['8','4']), 'version_mismatch')
            source_schemas = schemas(source); target_schemas = schemas(target)
            selected = req['schemas'] if kind == 'migrate' else source_schemas
            require(bool(selected) and all(name in source_schemas for name in selected), 'schema_missing')
            require(not any(name in target_schemas for name in selected), 'target_schema_exists')
            if kind == 'replicate':
                require(not target.run_sql('SHOW REPLICA STATUS').fetch_one(), 'target_has_replication')
            require(bool(scalar(target, 'SELECT @@global.local_infile')), 'local_infile_required')
            require(not scalar(target, 'SELECT @@global.read_only'), 'target_read_only')
            if kind == 'replicate':
                require(not target_schemas, 'target_not_empty')
                require(scalar(source, 'SELECT @@global.gtid_mode') == 'ON' and scalar(target, 'SELECT @@global.gtid_mode') == 'ON', 'gtid_required')
                require(bool(scalar(source, 'SELECT @@global.log_bin')), 'binlog_required')
                require(not scalar(target, 'SELECT @@global.gtid_executed'), 'target_gtid_not_empty')
                # Require a pre-created replication-only credential. Never
                # reuse the administration password in CHANGE SOURCE.
                connect(dict(req['source'], user=req['replication_user'], password=req['replication_password'])).close()
            Path('/work').mkdir(exist_ok=True)
            target_version = str(scalar(target, 'SELECT VERSION()')).split('-')[0].split('.')[:3]
            selection = {'schemas': selected, 'target_version': '.'.join(target_version)}
            if kind == 'migrate': selection['objects'] = objects(source, selected)
            json.dump(selection, open('/work/selection.json', 'w'))
        elif phase == 1:
            # Re-observing an already-completed dump is safe. Partial dumps are
            # task-owned files; no target database is changed during this phase.
            if not Path(dump + '/@.done.json').exists():
                if Path(dump).exists(): shutil.rmtree(dump)
                source = global_connect(req['source'])
                selection = json.load(open('/work/selection.json'))
                selected = selection['schemas']
                opts = {'consistent': True, 'threads': 2, 'showProgress': False, 'targetVersion': selection['target_version']}
                if kind == 'replicate':
                    util.dump_instance(dump, dict(opts, users=False))
                else:
                    util.dump_schemas(selected, dump, opts)
            meta = json.load(open(dump + '/@.json'))
            require(not meta.get('gtidExecutedInconsistent', False), 'inconsistent_gtid')
            if kind == 'replicate': require(bool(meta.get('gtidExecuted')), 'snapshot_gtid_missing')
        elif phase == 2:
            target = global_connect(req['target'])
            # The loader's own persistent progress journal permits recovery,
            # but automatic Job retries are disabled. Never resetProgress or
            # ignoreExistingObjects; existing unrelated data is never dropped.
            opts = {'threads': 2, 'showProgress': False, 'progressFile': '/work/load-progress.json'}
            if kind == 'replicate':
                opts.update({'skipBinlog': True, 'updateGtidSet': 'replace'})
            util.load_dump(dump, opts)
        elif kind == 'migrate' and phase == 3:
            target = connect(req['target'])
            selection = json.load(open('/work/selection.json'))
            selected = selection['schemas']
            # Dump completion + successful load is required, then verify every
            # selected object against the inventory captured while writes were stopped.
            for name in selected:
                require(name in schemas(target), 'load_schema_missing')
            require(objects(target, selected) == selection['objects'], 'load_objects_mismatch')
            emit({'result': {'schemas': selected, 'snapshot_loaded': True, 'application_switch_required': True}})
        elif kind == 'replicate' and phase == 3:
            target = connect(req['target'])
            target.run_sql("SET SESSION sql_mode = 'NO_BACKSLASH_ESCAPES'")
            row = replica(target, channel)
            if not row:
                require(not target.run_sql('SHOW REPLICA STATUS').fetch_one(), 'target_has_replication')
                target.run_sql('SET GLOBAL super_read_only = ON')
                # Persist across MySQL restarts, rather than only setting the
                # current process. System variables are not copied from source.
                target.run_sql('SET PERSIST super_read_only = ON')
                target.run_sql('CHANGE REPLICATION SOURCE TO SOURCE_HOST=' + quote_literal(req['source']['host']) + ', SOURCE_PORT=' + str(int(req['source']['port'])) + ', SOURCE_USER=' + quote_literal(req['replication_user']) + ', SOURCE_PASSWORD=' + quote_literal(req['replication_password']) + ", SOURCE_AUTO_POSITION=1, SOURCE_SSL=1 FOR CHANNEL '" + channel + "'")
            target.run_sql("START REPLICA FOR CHANNEL '" + channel + "'")
        elif kind == 'replicate' and phase == 4:
            target = connect(req['target'])
            while True:
                row = replica(target, channel)
                require(row is not None, 'replication_missing')
                require(not row.get('Last_IO_Errno') and not row.get('Last_SQL_Errno'), 'replication_thread_error')
                if row['Replica_IO_Running'] == 'Yes' and row['Replica_SQL_Running'] == 'Yes':
                    emit({'result': replication_observation(target, row)})
                    break
                emit({'waiting': 'replication_connecting'})
                time.sleep(5)
    else:
        raise Rejected('unsupported_kind')
    done.set()
    emit({'done': True})
except BaseException as error:
    # Error codes and allowlisted rejection reasons are useful; raw SQL,
    # usernames/passwords and connector error messages never leave this process.
    code = error.code if isinstance(error, Rejected) else 'mysql_command_failed'
    if kind == 'replication_discover' and code == 'mysql_command_failed':
        errno = getattr(error, 'code', None)
        errno = str(errno) if isinstance(errno, int) and 0 <= errno <= 9999 else '0'
        code += '@' + stage + ':' + errno
    if kind == 'provision' and code == 'mysql_command_failed':
        errno = getattr(error, 'code', None)
        errno = str(errno) if isinstance(errno, int) and 0 <= errno <= 9999 else '0'
        code += '@' + stage + ':' + errno
    emit({'error': code})
    sys.exit(1)
