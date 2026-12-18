# BackupBro

Panel backup sederhana untuk VPS, dengan [restic](https://restic.net/) sebagai mesin backup. Backup terjadwal ke storage pilihan Anda, label "Tahan ransomware" untuk tujuan yang terbukti tidak bisa dihapus dari VPS, dan pemulihan penuh ke VPS baru dari Recovery Kit.

> BackupBro sedang ditulis ulang dari nol dengan Go serta Bun + Hono. Belum ada yang bisa dipasang.

Desain tampilannya ada di `design/project/`: satu file `.dc.html` per layar, ditambah `canvas.json`.

Idenya terinspirasi dari [Backrest](https://github.com/garethgeorge/backrest), panel web untuk restic karya Gareth George.
