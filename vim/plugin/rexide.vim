" Opens files picked in Rex in this Vim. See autoload/rexide.vim.
if exists('g:loaded_rexide') || !has('channel') || v:version < 900
  finish
endif
let g:loaded_rexide = 1

augroup rexide
  autocmd!
  autocmd VimEnter * call rexide#connect()
  autocmd DirChanged * if rexide#connected() | call rexide#register() | endif
  autocmd VimLeavePre * call rexide#disconnect()
augroup END
