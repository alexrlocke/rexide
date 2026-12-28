" rexide.vim connects Vim to rexide's picker. It needs Vim 9 with channel
" support.
"
" A file that you pick over this Vim opens in it. The plugin also provides the
" list for the buffers picker. It registers with the rexide server for its Rex
" block, and never starts the server itself.
"
" Options:
"
"   g:rexide_socket  the path of the server's socket (default: the same as rexide)
"   g:rexide_block   the ID of the Rex block that Vim runs in (default: $REX_BLOCK)

let s:ch = v:null
let s:next = 0
let s:pending = {}
let s:retry = 0
let s:timer = -1
let s:stopped = 0

function! rexide#socket() abort
  if exists('g:rexide_socket')
    return g:rexide_socket
  endif
  let l:dir = $REXIDE_DIR
  if l:dir ==# ''
    let l:dir = $XDG_RUNTIME_DIR !=# '' ? $XDG_RUNTIME_DIR . '/rexide' : '/tmp/rexide-' . trim(system('id -u'))
  endif
  return l:dir . '/rexide.sock'
endfunction

function! s:send(msg) abort
  if s:ch is v:null || ch_status(s:ch) !=# 'open'
    return 0
  endif
  let a:msg.v = 1
  call ch_sendraw(s:ch, json_encode(a:msg) . "\n")
  return 1
endfunction

" rexide#call(method, params, Cb) calls the server. Cb(result, err) runs when
" it answers.
function! rexide#call(method, params, ...) abort
  let s:next += 1
  if a:0
    let s:pending[s:next] = a:1
  endif
  if !s:send({'id': s:next, 'method': a:method, 'params': empty(a:params) ? {} : a:params})
    if a:0
      call remove(s:pending, s:next)
      call a:1(v:null, 'not connected')
    endif
  endif
endfunction

function! s:path(it) abort
  return get(a:it, 'abspath', '') !=# '' ? a:it.abspath : get(a:it, 'path', '')
endfunction

function! s:deliver(p) abort
  let l:items = get(a:p, 'items', [])
  let l:how = get(a:p, 'verb', 'edit')
  if l:how ==# 'qflist'
    let l:list = []
    for l:it in l:items
      call add(l:list, {'filename': s:path(l:it), 'lnum': get(l:it, 'line', 1), 'col': get(l:it, 'col', 1), 'text': get(l:it, 'text', '')})
    endfor
    call setqflist([], ' ', {'title': 'rexide', 'items': l:list})
    copen
    return {}
  endif
  let l:cmd = get({'edit': 'edit', 'split': 'split', 'vsplit': 'vsplit', 'tab': 'tabedit'}, l:how, 'edit')
  let l:first = 1
  for l:it in l:items
    let l:path = s:path(l:it)
    if l:path ==# ''
      continue
    endif
    if l:first
      execute l:cmd fnameescape(l:path)
      if get(l:it, 'line', 0) > 0
        call cursor(l:it.line, max([1, get(l:it, 'col', 1)]))
        normal! zz
      endif
      let l:first = 0
    else
      execute 'badd' fnameescape(l:path)
    endif
  endfor
  redraw
  return {}
endfunction

function! s:buffers() abort
  let l:out = []
  for l:b in getbufinfo({'buflisted': 1})
    if l:b.name ==# ''
      continue
    endif
    let l:e = {'path': l:b.name, 'name': fnamemodify(l:b.name, ':t'), 'modified': l:b.changed ? v:true : v:false, 'current': l:b.bufnr == bufnr('%') ? v:true : v:false}
    if l:b.bufnr == bufnr('%')
      let l:e.line = line('.')
      call insert(l:out, l:e)
    else
      if l:b.lnum > 0
        let l:e.line = l:b.lnum
      endif
      call add(l:out, l:e)
    endif
  endfor
  return {'items': l:out}
endfunction

function! s:list(p) abort
  if get(a:p, 'name', '') ==# 'buffers'
    return s:buffers()
  endif
  throw 'no source ' . get(a:p, 'name', '')
endfunction

let s:methods = {'receiver.deliver': function('s:deliver'), 'source.list': function('s:list')}

function! s:on_line(ch, line) abort
  try
    let l:msg = json_decode(a:line)
  catch
    return
  endtry
  if type(l:msg) != v:t_dict
    return
  endif
  if has_key(l:msg, 'method')
    let l:reply = {'id': get(l:msg, 'id', 0)}
    if has_key(s:methods, l:msg.method)
      try
        let l:reply.result = s:methods[l:msg.method](get(l:msg, 'params', {}))
      catch
        let l:reply.error = {'code': 'internal', 'message': v:exception}
      endtry
    else
      let l:reply.error = {'code': 'unknown_method', 'message': 'no method ' . l:msg.method}
    endif
    if l:reply.id
      call s:send(l:reply)
    endif
    return
  endif
  let l:id = get(l:msg, 'id', 0)
  if has_key(s:pending, l:id)
    let l:Cb = remove(s:pending, l:id)
    call l:Cb(get(l:msg, 'result', v:null), has_key(l:msg, 'error') ? l:msg.error.message : v:null)
  endif
endfunction

function! s:on_close(ch) abort
  let s:ch = v:null
  call s:later()
endfunction

" The server exits when it is idle, and starts again with the next picker. Look
" for it every few seconds at first, and then once a minute.
function! s:later() abort
  if s:stopped || s:timer != -1
    return
  endif
  let s:retry = min([s:retry + 1, 12])
  let s:timer = timer_start(s:retry * 5000, {-> s:retry_now()})
endfunction

function! s:retry_now() abort
  let s:timer = -1
  call rexide#connect()
endfunction

" rexide#connect() connects to the server and registers this Vim. It returns
" whether Vim is connected. It does not start the server.
function! rexide#connect() abort
  if s:ch isnot v:null && ch_status(s:ch) ==# 'open'
    return 1
  endif
  let s:stopped = 0
  let l:sock = rexide#socket()
  if !filereadable(l:sock) && getftype(l:sock) !=# 'socket'
    call s:later()
    return 0
  endif
  try
    let l:ch = ch_open('unix:' . l:sock, {'mode': 'nl', 'callback': function('s:on_line'), 'close_cb': function('s:on_close')})
  catch
    call s:later()
    return 0
  endtry
  if ch_status(l:ch) !=# 'open'
    call s:later()
    return 0
  endif
  let s:ch = l:ch
  let s:retry = 0
  call rexide#register()
  return 1
endfunction

" rexide#register() tells the server which block this Vim runs in and what it
" accepts.
function! rexide#register() abort
  let l:block = exists('g:rexide_block') ? g:rexide_block : $REX_BLOCK
  call rexide#call('receiver.register', {'kind': 'vim', 'name': 'Vim', 'pids': [getpid()], 'cwd': getcwd(),
        \ 'blocks': l:block ==# '' ? [] : [l:block],
        \ 'verbs': ['edit', 'split', 'vsplit', 'tab', 'qflist'], 'kinds': ['file', 'match', 'range'], 'sources': ['buffers']})
endfunction

function! rexide#disconnect() abort
  let s:stopped = 1
  if s:timer != -1
    call timer_stop(s:timer)
    let s:timer = -1
  endif
  if s:ch isnot v:null
    call ch_close(s:ch)
    let s:ch = v:null
  endif
endfunction

function! rexide#connected() abort
  return s:ch isnot v:null && ch_status(s:ch) ==# 'open'
endfunction
