import sqlite3, sys, json
db = '/tmp/omni-accept/cluster/omni.db'
con = sqlite3.connect('file:%s?mode=ro' % db, uri=True)
tables = [r[0] for r in con.execute("select name from sqlite_master where type='table' order by 1")]
print('TABLES:', tables)
for t in tables:
    cols = [r[1] for r in con.execute('PRAGMA table_info(%s)' % t)]
    n = con.execute('SELECT count(*) FROM %s' % t).fetchone()[0]
    print(t, n, cols)
print('integrity:', con.execute('PRAGMA integrity_check').fetchone()[0])
for t in ['connection', 'app_user', 'user', 'safety_token', 'user_pref', 'audit']:
    if t in tables:
        rows = con.execute('SELECT * FROM %s LIMIT 3' % t).fetchall()
        print('SAMPLE', t, rows)
con.close()
