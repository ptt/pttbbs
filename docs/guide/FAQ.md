# 常見問題

這篇文章描述 PttBBS 中常被問到的問題及解決方式。

1. [PttBBS 的討論區，以及如何寄送修改給官方](#1-pttbbs-的討論區以及如何寄送修改給官方)
2. [在 BSD, MacOSX 底下出現 make 錯誤](#2-在-bsd-macosx-底下出現-make-錯誤)
3. [加大 shared-memory](#3-加大-shared-memory)
4. [設定 group](#4-設定-group)
5. [五子棋盤沒有出現](#5-五子棋盤沒有出現)
6. [sendmail.cf 要改的地方（參考用）（by DavidYu）](#6-sendmailcf-要改的地方參考用by-davidyu)
7. [如何讓用 ssh 方式進 bbs 不用密碼](#7-如何讓用-ssh-方式進-bbs-不用密碼)

## 1. PttBBS 的討論區，以及如何寄送修改給官方

主要討論區位於批踢踢實業坊（telnet://ptt.cc）的 PttCurrent 看板。

當你作了某些偉大的修改想與人分享時（不管是寫了個新遊戲，或是改善了什麼界面），
可以用 svn/git/... 作出 diff 並貼在 PttCurrent 上，或是直接到 github 上 pull request。

pttbbs 的 maintainers 會視情況（通常是考慮效能因素與安全問題）決定要不要把
這些修改整合進官方版本中。

如果你的修改沒進入官方 source tree 也沒關係，有興趣的其它開發者們可以自行到
PttCurrent 或 github 上去抓取並套用你的修改 - 這也是 Open Source 的精神。

## 2. 在 BSD, MacOSX 底下出現 make 錯誤

這些系統設是 BSD Make，但 PTTBBS 改用 GNU make 了。請安裝並使用 gmake。

## 3. 加大 shared-memory

請在 `/etc/sysctl.conf` 裡面加入

in FreeBSD:

```
kern.ipc.shmmax=104857600
kern.ipc.shmall=25600
```

in Linux:

```
kernel.shmmax=104857600
kernel.shmall=25600
```

這兩個數值可視須要調整，在重新開機後會生效。

## 4. 設定 group

以 FreeBSD 為例，您須要更動 `/etc/group` 這個檔案。`/etc/group` 的語法是：

```
group:passwd:gid:member
```

- group 是該 group 的名字，
- passwd 一般情況下不設，以 `*` 代替，
- gid 為一個十進位的數字，最好不要和其他的重複，
- member 為哪些人有在該群組內，以逗號（`,`）隔開。

詳細用法請見 group(5)。

例如您要將 aaa, bbb 加入 bbsadm 這個 group，您可能會用：

```
bbsadm:*:9876:aaa,bbb
```

在設定完成後，原來已經登入的使用者須要重新登入，才會重新載入至新設的 group 內。
您可以參考 group(5)。

## 5. 五子棋盤沒有出現

請將 `sample/etc/@five` 拷貝到 `~bbs/etc/` 即可。

## 6. sendmail.cf 要改的地方（參考用）（by DavidYu）

要注意，tab 和 space 不能混用。

```
######################################
###   Ruleset 0 -- Parse Address   ###
######################################
S0

R$*                     $: $>Parse0 $1          initial parsing
R<@>                    $#local $: <@>          special case error msgs
R$*                     $: $>98 $1              handle local hacks
R$+.bbs < @ $=w .>      $#bbsmail $: $1         bbs mail gateway
^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
R$*                     $: $>Parse1 $1          final parsing

......

# handle locally delivered names
R$+.bbs                 $#bbsmail $:$1                  bbs mail gateway
^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
R$=L                    $#local $: @ $1                 special local names
R$+                     $#local $: $1                   regular local names

###########################################################################
###   Ruleset 5 -- special rewriting after aliases have been expanded   ###
###########################################################################

......

##################################################
###   Local and Program Mailer specification   ###
##################################################

#####  @(#)local.m4     8.30 (Berkeley) 6/30/1998  #####

Mlocal,         P=/usr/libexec/mail.local, F=lsDFMAw5:/|@qSXfmnz9P, S=10/30,
R=
                T=DNS/RFC822/X-Unix,
                A=mail.local -l
Mprog,          P=/bin/sh, F=lsDFMoqeu9, S=10/30, R=20/40, D=$z:/,
                T=X-Unix,
                A=sh -c $u
Mbbsmail,       P=/home/bbs/bin/bbsmail, F=lsSDFMhPu, U=bbs, S=10,R=20/40,
^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
                A=bbsmail $u
^^^^^^^^^^^^^^^^^^^^^^^^^^^^
```

## 7. 如何讓用 ssh 方式進 bbs 不用密碼

先在 `/etc/ssh/sshd_config` 中把

```
#PermitEmptyPasswords no
```

改成

```
PermitEmptyPasswords yes
```

若您使用 FreeBSD 4.x，請改 `/etc/pam.conf`，在

```
sshd    auth    required        pam_unix.so                     try_first_pass
```

這行最後面再加上 `nullok`。

若您使用 FreeBSD 5.x，請改 `/etc/pam.d/sshd`，在

```
auth            required        pam_unix.so             no_warn try_first_pass
```

這行最後面再加上 `nullok`。

若您使用 Debian 9，請改 `/etc/pam.d/common-auth`，在

```
auth   [success=1 default=ignore]      pam_unix.so nullok_secure
```

去掉 `nullok_secure` 後面加上 `try_first_pass nullok`。
