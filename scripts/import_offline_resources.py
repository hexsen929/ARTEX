#!/usr/bin/env python3
"""Stage an offline corpus from an explicitly supplied release archive.
No application/database mutation; no archive scripts are run. Activate the
output only after checking its manifest. Existing output is never overwritten.
"""
import argparse,contextlib,hashlib,json,os,shutil,sqlite3,stat,tarfile,tempfile,zipfile
from pathlib import Path,PurePosixPath,PureWindowsPath

MAX_TOTAL=2*1024*1024*1024
MAX_FILE=512*1024*1024
MAX_MEMBERS=200000
TEXT={'.md','.txt','.rst','.py','.js','.ts','.sh','.yaml','.yml','.json','.html','.go','.ps1','.sql'}

def stage(archive,output,expected):
    with archive.open('rb') as source: digest=hashlib.file_digest(source,'sha256').hexdigest()
    if expected and digest!=expected: raise ValueError('archive SHA-256 mismatch')
    output.parent.mkdir(mode=0o700,parents=True,exist_ok=True)
    if output.exists() or output.is_symlink(): raise ValueError('output directory already exists; refusing overwrite')
    work=Path(tempfile.mkdtemp(prefix='.openai-offline-',dir=output.parent));work.chmod(0o700)
    try: _stage(archive,work,digest,output)
    except BaseException:
        shutil.rmtree(work,ignore_errors=True)
        raise

@contextlib.contextmanager
def archive_members(archive):
    if zipfile.is_zipfile(archive):
        with zipfile.ZipFile(archive) as bundle:
            def entries():
                for info in bundle.infolist():
                    name=info.filename
                    mode=(info.external_attr>>16)&0xffff
                    kind=stat.S_IFMT(mode)
                    regular=(kind in (0,stat.S_IFREG)) and not info.is_dir()
                    yield name,info.file_size,regular,kind,lambda item=info:bundle.open(item)
            yield entries()
        return
    if not tarfile.is_tarfile(archive): raise ValueError('archive must be tar.gz or zip')
    with tarfile.open(archive,'r:*') as bundle:
        def entries():
            for info in bundle:
                # TarInfo.mode holds permission bits, not the archive member type.
                # Hard links must be refused too: they can reference another name.
                kind=stat.S_IFREG if info.isfile() else stat.S_IFDIR if info.isdir() else stat.S_IFLNK
                yield info.name,info.size,info.isfile(),kind,lambda item=info:bundle.extractfile(item)
        yield entries()

def _stage(archive,output,digest,final_output):
    total=0;files=0;members=0
    with archive_members(archive) as entries:
        for name,size,regular,kind,open_member in entries:
            members+=1
            if members>MAX_MEMBERS: raise ValueError('archive contains too many members')
            normalized=name.replace('\\','/')
            p=PurePosixPath(normalized);windows=PureWindowsPath(name)
            if p.is_absolute() or windows.is_absolute() or windows.drive or '..' in p.parts or '\0' in name:
                raise ValueError('unsafe archive path')
            if len(p.parts)<2: continue
            rel=PurePosixPath(*p.parts[1:])
            selected=(str(rel) in ('redteam/knowledge.db','redteam/cve.db','redteam/trickest.db','sql/artex_schema.sql.gz','install-manifest.json','LICENSE','NOTICE','安装说明.md','SOURCE-OFFER.txt') or str(rel).startswith(('redteam/pocs/','redteam/kb-tgsec/','redteam/exploitarium/','skills/_domains/','nuclei-templates/','data/tools/mcp/','data/tools/wordlists/','data/tools/suo5-payloads/')) or (str(rel).startswith('skills/') and not str(rel).startswith('skills/_domains/')))
            if not selected: continue
            if p.name in ('','.') or not regular:
                if kind not in (0,stat.S_IFDIR): raise ValueError('resource symlinks/devices are refused')
                continue
            if size<0 or size>MAX_FILE: raise ValueError('resource file exceeds limit')
            total+=size
            if total>MAX_TOTAL: raise ValueError('resource tree exceeds limit')
            target=output/str(rel);target.parent.mkdir(parents=True,exist_ok=True,mode=0o700)
            src=open_member()
            if src is None: raise ValueError('archive member cannot be read')
            with src,target.open('xb') as f:
                copied=0
                while b:=src.read(1024*1024):
                    copied+=len(b)
                    if copied>size or copied>MAX_FILE: raise ValueError('archive member size mismatch')
                    f.write(b)
                if copied!=size: raise ValueError('archive member size mismatch')
            target.chmod(0o600);files+=1
    index_stats=build_catalog(output)
    manifest={'format':1,'catalog_format':2,'archive_sha256':digest,'files':files,'bytes':total,**index_stats,'databases':{}}
    for name,table in [('redteam/knowledge.db','poc'),('redteam/cve.db','cve'),('redteam/trickest.db','cve_poc')]:
        p=output/name
        with contextlib.closing(sqlite3.connect(p.resolve().as_uri()+'?mode=ro&immutable=1',uri=True)) as c:
            n=c.execute('SELECT count(*) FROM '+table).fetchone()[0]
        with p.open('rb') as source: checksum=hashlib.file_digest(source,'sha256').hexdigest()
        manifest['databases'][name]={'count':n,'sha256':checksum}
    (output/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n')
    os.replace(output,final_output)
    print(json.dumps(manifest,ensure_ascii=False,indent=2))

def build_catalog(root):
    """Build an FTS catalog while retaining all distinct source paths."""
    root=Path(root)
    fd,name=tempfile.mkstemp(prefix='.catalog-reindex-',suffix='.db',dir=root)
    os.close(fd);catalog=Path(name)
    count=0;duplicates=0;truncated=0;seen=set()
    try:
        with contextlib.closing(sqlite3.connect(catalog)) as index:
            index.execute('CREATE TABLE documents(id INTEGER PRIMARY KEY,path TEXT UNIQUE,title TEXT,content TEXT,sha256 TEXT)')
            index.execute("CREATE VIRTUAL TABLE documents_fts USING fts5(title,content,content='documents',content_rowid='id',tokenize='trigram')")
            for p in sorted(root.rglob('*')):
                if not p.is_file() or p.relative_to(root).as_posix() in ('manifest.json','catalog.db') or p.suffix.lower() not in TEXT or p.stat().st_size>4*1024*1024: continue
                b=p.read_bytes()
                if b'\0' in b: continue
                sha=hashlib.sha256(b).hexdigest()
                # Duplicate content still receives a row for each path. Skill
                # lookup and search results must retain the selected source path.
                if sha in seen: duplicates+=1
                else: seen.add(sha)
                try: text=b.decode('utf-8')
                except UnicodeDecodeError: continue
                if len(text.encode())>256*1024: text=text.encode()[:256*1024].decode('utf-8','ignore');truncated+=1
                title=next((v.lstrip('#').strip() for v in text.splitlines()[:12] if v.startswith('#')),p.stem)[:500]
                index.execute('INSERT INTO documents(path,title,content,sha256) VALUES(?,?,?,?)',(p.relative_to(root).as_posix(),title,text,sha))
            index.execute("INSERT INTO documents_fts(documents_fts) VALUES('rebuild')")
            count=index.execute('SELECT count(*) FROM documents').fetchone()[0]
            index.commit()
        with catalog.open('rb') as source:
            os.fsync(source.fileno())
        catalog.chmod(0o600)
        os.replace(catalog,root/'catalog.db')
        return {'corpus_count':count,'duplicate_content_paths':duplicates,'duplicate_contents_skipped':0,'index_truncated':truncated}
    finally:
        if catalog.exists(): catalog.unlink()

def reindex(root,expected):
    root=Path(root)
    manifest_path=root/'manifest.json'
    manifest=json.loads(manifest_path.read_text(encoding='utf-8'))
    if manifest.get('archive_sha256')!=expected:
        raise ValueError('installed snapshot archive SHA-256 does not match the expected source')
    for name,table in [('redteam/knowledge.db','poc'),('redteam/cve.db','cve'),('redteam/trickest.db','cve_poc')]:
        path=root/name
        with path.open('rb') as source: checksum=hashlib.file_digest(source,'sha256').hexdigest()
        if checksum!=manifest.get('databases',{}).get(name,{}).get('sha256'):
            raise ValueError(f'{name} does not match the installed manifest')
        with contextlib.closing(sqlite3.connect(path.resolve().as_uri()+'?mode=ro&immutable=1',uri=True)) as c:
            count=c.execute('SELECT count(*) FROM '+table).fetchone()[0]
        if count!=manifest['databases'][name]['count']:
            raise ValueError(f'{name} count does not match the installed manifest')
    stats=build_catalog(root)
    manifest.update(stats);manifest['catalog_format']=2
    with tempfile.NamedTemporaryFile('w',encoding='utf-8',dir=root,delete=False,prefix='.manifest-reindex-',suffix='.json') as f:
        json.dump(manifest,f,ensure_ascii=False,indent=2);f.write('\n');f.flush();os.fsync(f.fileno());temp=Path(f.name)
    temp.chmod(0o600);os.replace(temp,manifest_path)
    print(json.dumps(manifest,ensure_ascii=False,indent=2))

if __name__=='__main__':
    a=argparse.ArgumentParser(description=__doc__);a.add_argument('archive',type=Path,nargs='?');a.add_argument('output',type=Path,nargs='?');a.add_argument('--sha256',required=True);a.add_argument('--reindex-directory',type=Path);v=a.parse_args()
    if v.reindex_directory:
        reindex(v.reindex_directory,v.sha256)
    elif v.archive and v.output:
        stage(v.archive,v.output,v.sha256)
    else:
        a.error('provide archive and output, or --reindex-directory')
