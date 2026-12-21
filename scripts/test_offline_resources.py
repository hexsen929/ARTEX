"""Offline staging fixture tests; no challenge programs or DB server are run."""
import hashlib,importlib.util,io,json,sqlite3,tarfile,tempfile,unittest,zipfile
from pathlib import Path
SCRIPT=Path(__file__).with_name('import_offline_resources.py')
SPEC=importlib.util.spec_from_file_location('offline_resources',SCRIPT);m=importlib.util.module_from_spec(SPEC);SPEC.loader.exec_module(m)

def sqlite_bytes(schema):
 with tempfile.TemporaryDirectory() as d:
  p=Path(d)/'fixture.db';c=sqlite3.connect(p);c.executescript(schema);c.commit();c.close();return p.read_bytes()

def members():
 return {
  'OpenAI/redteam/knowledge.db':sqlite_bytes('CREATE TABLE poc(code TEXT); INSERT INTO poc VALUES(\'fixture\');'),
  'OpenAI/redteam/cve.db':sqlite_bytes('CREATE TABLE cve(id TEXT); INSERT INTO cve VALUES(\'CVE-FIXTURE\');'),
  'OpenAI/redteam/kb-tgsec/domain/SKILL.md':b'# Fixture\nsearchable marker-8492\n',
  'OpenAI/redteam/kb-tgsec/copy/SKILL.md':b'# Fixture\nsearchable marker-8492\n',
  'OpenAI/redteam/exploitarium/fixture.md':b'# Exploitarium\nsearchable marker-8492\n',
  'OpenAI/skills/_domains/web-security/fixture.md':b'# Domains\nsearchable domain-marker-3812\n',
  'OpenAI/data/tools/wordlists/top.txt':b'admin\nlogin\n',
  'OpenAI/data/tools/suo5-payloads/suo5.php':b'<?php // inert template\n',
  'OpenAI/redteam/trickest.db':sqlite_bytes('CREATE TABLE cve_poc(cve_id TEXT); INSERT INTO cve_poc VALUES(\'CVE-FIXTURE-TRICKEST\');'),
 }
class OfflineResourceTests(unittest.TestCase):
 def test_stages_zip_and_deduplicates_text(self):
  with tempfile.TemporaryDirectory() as d:
   root=Path(d);archive=root/'fixture.zip'
   with zipfile.ZipFile(archive,'w',zipfile.ZIP_DEFLATED) as z:
    for name,body in members().items():z.writestr(name,body)
   target=root/'resources'
   with archive.open('rb') as source:digest=hashlib.file_digest(source,'sha256').hexdigest()
   m.stage(archive,target,digest);manifest=json.loads((target/'manifest.json').read_text())
   self.assertEqual(manifest['corpus_count'],3);self.assertEqual(manifest['duplicate_contents_skipped'],1)
   self.assertEqual(manifest['databases']['redteam/knowledge.db']['count'],1)
   self.assertEqual(manifest['databases']['redteam/trickest.db']['count'],1)
   self.assertTrue((target/'data/tools/wordlists/top.txt').is_file())
   c=sqlite3.connect(f'file:{target}/catalog.db?mode=ro',uri=True)
   try:
    self.assertEqual(c.execute('SELECT count(*) FROM documents_fts WHERE documents_fts MATCH ?',('"marker-8492"',)).fetchone()[0],2)
    self.assertEqual(c.execute('SELECT count(*) FROM documents_fts WHERE documents_fts MATCH ?',('"domain-marker-3812"',)).fetchone()[0],1)
   finally:c.close()
 def test_stages_tar_and_refuses_existing_destination(self):
  with tempfile.TemporaryDirectory() as d:
   root=Path(d);archive=root/'fixture.tar.gz'
   with tarfile.open(archive,'w:gz') as tar:
    for name,body in members().items():
     info=tarfile.TarInfo(name);info.size=len(body);tar.addfile(info,io.BytesIO(body))
   target=root/'resources';m.stage(archive,target,'')
   with self.assertRaisesRegex(ValueError,'already exists'):m.stage(archive,target,'')
 def test_rejects_bad_hash_and_traversal_without_leaving_output(self):
  with tempfile.TemporaryDirectory() as d:
   root=Path(d);archive=root/'bad.tar.gz'
   with tarfile.open(archive,'w:gz') as tar:
    body=b'x';info=tarfile.TarInfo('OpenAI/redteam/kb-tgsec/../outside.md');info.size=1;tar.addfile(info,io.BytesIO(body))
   target=root/'out'
   with self.assertRaisesRegex(ValueError,'SHA-256'):m.stage(archive,target,'0'*64)
   with self.assertRaisesRegex(ValueError,'unsafe archive path'):m.stage(archive,target,'')
   self.assertFalse(target.exists());self.assertEqual(list(root.glob('.openai-offline-*')),[])
 def test_rejects_unexpected_filesystem_members(self):
  with tempfile.TemporaryDirectory() as d:
   root=Path(d);archive=root/'link.zip'
   info=zipfile.ZipInfo('OpenAI/redteam/kb-tgsec/escape.md');info.create_system=3;info.external_attr=(0o120777<<16)
   with zipfile.ZipFile(archive,'w') as z:z.writestr(info,'link')
   with self.assertRaisesRegex(ValueError,'symlinks'):m.stage(archive,root/'out','')
 def test_rejects_tar_symlink_and_hardlink_members(self):
  for kind in [tarfile.SYMTYPE,tarfile.LNKTYPE]:
   with self.subTest(kind=kind),tempfile.TemporaryDirectory() as d:
    root=Path(d);archive=root/'link.tar.gz'
    with tarfile.open(archive,'w:gz') as tar:
     link=tarfile.TarInfo('OpenAI/redteam/kb-tgsec/escape.md');link.type=kind;link.linkname='/etc/passwd';tar.addfile(link)
    with self.assertRaisesRegex(ValueError,'symlinks'):m.stage(archive,root/'out','')
    self.assertFalse((root/'out').exists());self.assertEqual(list(root.glob('.openai-offline-*')),[])
 def test_refuses_a_dangling_symlink_destination(self):
  with tempfile.TemporaryDirectory() as d:
   root=Path(d);archive=root/'fixture.zip'
   with zipfile.ZipFile(archive,'w') as z:
    for name,body in members().items():z.writestr(name,body)
   target=root/'resources';target.symlink_to(root/'absent',target_is_directory=True)
   with self.assertRaisesRegex(ValueError,'already exists'):m.stage(archive,target,'')
   self.assertTrue(target.is_symlink());self.assertFalse((root/'absent').exists())
if __name__=='__main__':unittest.main()
