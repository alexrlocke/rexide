" Tests the Vim plugin against a real rexide server:
"
"   REXIDE_BIN=./rexide vim -Nu NONE -i NONE -es -S test/vim/adapter_test.vim
"
" It prints "N passed, M failed", and exits with an error if a test fails.
set nocompatible
let s:root = expand('<sfile>:p:h:h:h')
execute 'set rtp^=' . s:root . '/vim'
runtime plugin/rexide.vim
let s:out = []
let s:failed = 0
let s:passed = 0
function! s:check(what, want, got) abort
  if a:want ==# a:got
    let s:passed += 1
  else
    let s:failed += 1
    call add(s:out, 'FAIL ' . a:what . ': want ' . string(a:want) . ', got ' . string(a:got))
  endif
endfunction
function! s:wait(cond, ms) abort
  let l:t = 0
  while !eval(a:cond) && l:t < a:ms
    sleep 10m
    let l:t += 10
  endwhile
  return eval(a:cond)
endfunction

" The directory is in /tmp because $TMPDIR is too long for a socket path on
" macOS.
let s:dir = '/tmp/rxv' . getpid()
call mkdir(s:dir . '/work', 'p')
call writefile(['one', 'two', 'three'], s:dir . '/work/a.txt')
let g:rexide_socket = s:dir . '/run/rexide.sock'
let g:rexide_block = 'block:vimtest'
let s:srv = job_start([$REXIDE_BIN, 'serve', '--dir', s:dir . '/run', '--state', s:dir . '/state', '--idle', '-1s'])
call s:check('socket', 1, s:wait('getftype(g:rexide_socket) ==# "socket"', 5000))
call s:check('connect', 1, rexide#connect())

" s:sync calls the server and waits for its answer.
let s:res = v:null
let s:done = 0
function! s:Got(r, e) abort
  let s:res = a:r
  let s:done = 1
endfunction
function! s:sync(method, params) abort
  let s:done = 0
  let s:res = v:null
  call rexide#call(a:method, a:params, function('s:Got'))
  call s:wait('s:done', 5000)
  return s:res
endfunction

let s:pid = getpid()
let s:found = 0
for s:i in range(50)
  let s:r = s:sync('receiver.find', {'pids': [s:pid]})
  if type(s:r) == v:t_dict && get(s:r, 'kind', '') ==# 'vim'
    let s:found = 1
    break
  endif
  sleep 20m
endfor
call s:check('registered by pid', 1, s:found)
let s:r = s:sync('receiver.find', {'block': 'block:vimtest'})
call s:check('registered by block', 'vim', type(s:r) == v:t_dict ? get(s:r, 'kind', '') : '')
call s:check('its name', 'Vim', type(s:r) == v:t_dict ? get(s:r, 'name', '') : '')

" Each case is a verb, a line, and the number of windows afterwards.
call writefile(['x'], s:dir . '/work/b.txt')
for [s:name, s:verb, s:file, s:line, s:wins] in [
      \ ['edit at a line', 'edit', 'a.txt', 2, 1],
      \ ['vsplit', 'vsplit', 'b.txt', 1, 2],
      \ ['tab', 'tab', 'a.txt', 3, 1]]
  let s:r = s:sync('receiver.deliver', {'block': 'block:vimtest', 'pids': [s:pid], 'verb': s:verb, 'kind': 'file',
        \ 'items': [{'abspath': s:dir . '/work/' . s:file, 'line': s:line}]})
  call s:check(s:name . ': delivered', v:true, type(s:r) == v:t_dict ? get(s:r, 'delivered', v:false) : v:false)
  call s:check(s:name . ': file', s:file, expand('%:t'))
  call s:check(s:name . ': line', s:line, line('.'))
  call s:check(s:name . ': windows', s:wins, winnr('$'))
endfor
tabonly
only
let s:r = s:sync('receiver.deliver', {'block': 'block:vimtest', 'verb': 'edit', 'kind': 'item', 'items': [{'text': 'x'}]})
call s:check('plain items: not delivered', v:false, type(s:r) == v:t_dict ? get(s:r, 'delivered', v:true) : v:true)
execute 'edit' fnameescape(s:dir . '/work/a.txt')

let s:o = s:sync('picker.open', {'spec': {'source': 'buffers', 'name': 'buffers'}, 'origin': {'pids': [s:pid], 'cwd': s:dir . '/work'}})
let s:p = s:sync('picker.query', {'id': s:o.id, 'query': '', 'limit': 10, 'width': 80})
let s:texts = []
for s:row in get(s:p, 'rows', [])
  call add(s:texts, join(map(copy(s:row.s), 'v:val.t'), ''))
endfor
call s:check('buffers', 1, len(s:texts) >= 1 && s:texts[0] =~# 'a\.txt')

call rexide#disconnect()
call job_stop(s:srv)
call delete(s:dir, 'rf')
call add(s:out, s:passed . ' passed, ' . s:failed . ' failed')
call writefile(s:out, '/dev/stderr')
execute s:failed ? 'cquit 1' : 'qall!'
