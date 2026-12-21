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
            selected=(str(rel) in ('redteam/knowledge.db','redteam/cve.db','redteam/trickest.db') or str(rel).startswith(('redteam/pocs/','redteam/kb-tgsec/','redteam/exploitarium/','skills/_domains/','data/tools/wordlists/','data/tools/suo5-payloads/')))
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
    with contextlib.closing(sqlite3.connect(output/'catalog.db')) as index:
        index.execute('CREATE TABLE documents(id INTEGER PRIMARY KEY,path TEXT UNIQUE,title TEXT,content TEXT,sha256 TEXT)')
        index.execute("CREATE VIRTUAL TABLE documents_fts USING fts5(title,content,content='documents',content_rowid='id',tokenize='trigram')")
        seen=set();duplicates=0;truncated=0
        roots=[output/'redteam/kb-tgsec',output/'redteam/exploitarium',output/'redteam/pocs',output/'skills/_domains']
        for root in roots:
            if not root.exists():continue
            for p in sorted(root.rglob('*')):
                if not p.is_file() or p.suffix.lower() not in TEXT or p.stat().st_size>4*1024*1024: continue
                b=p.read_bytes()
                if b'\0' in b: continue
                sha=hashlib.sha256(b).hexdigest()
                if sha in seen: duplicates+=1;continue
                seen.add(sha)
                try: text=b.decode('utf-8')
                except UnicodeDecodeError: continue
                # The index is bounded. The untouched original remains in the staged tree.
                if len(text.encode())>256*1024: text=text.encode()[:256*1024].decode('utf-8','ignore');truncated+=1
                title=next((v.lstrip('#').strip() for v in text.splitlines()[:12] if v.startswith('#')),p.stem)[:500]
                index.execute('INSERT INTO documents(path,title,content,sha256) VALUES(?,?,?,?)',(p.relative_to(output).as_posix(),title,text,sha))
        index.execute("INSERT INTO documents_fts(documents_fts) VALUES('rebuild')")
        count=index.execute('SELECT count(*) FROM documents').fetchone()[0];index.commit()
    manifest={'format':1,'archive_sha256':digest,'files':files,'bytes':total,'corpus_count':count,'duplicate_contents_skipped':duplicates,'index_truncated':truncated,'databases':{}}
    for name,table in [('redteam/knowledge.db','poc'),('redteam/cve.db','cve'),('redteam/trickest.db','cve_poc')]:
        p=output/name
        with contextlib.closing(sqlite3.connect(p.resolve().as_uri()+'?mode=ro&immutable=1',uri=True)) as c:
            n=c.execute('SELECT count(*) FROM '+table).fetchone()[0]
        with p.open('rb') as source: checksum=hashlib.file_digest(source,'sha256').hexdigest()
        manifest['databases'][name]={'count':n,'sha256':checksum}
    (output/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n')
    os.replace(output,final_output)
    print(json.dumps(manifest,ensure_ascii=False,indent=2))

if __name__=='__main__':
    a=argparse.ArgumentParser(description=__doc__);a.add_argument('archive',type=Path);a.add_argument('output',type=Path);a.add_argument('--sha256',required=True);v=a.parse_args();stage(v.archive,v.output,v.sha256)
