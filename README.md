# Parse Dynamic | Panduan bisnis dan operasional

Parse Dynamic membaca laporan bank dan menyimpan rincian transaksi atau rekap
ke tabel SQL Server. Tim operasional dapat menggunakan hasilnya untuk rekonsiliasi.
**Status selesai menunjukkan data sudah tersimpan.** Untuk memastikan laporan
lengkap, cocokkan jumlah rincian dan nominal dengan laporan sumber.

Untuk instalasi, konfigurasi, dan penanganan error, buka
[panduan teknis](README-TEKNIS.md). Untuk membuat paket aplikasi, langsung ke
[build offline di Windows](README-TEKNIS.md#build-offline-di-windows).

Untuk menjalankan laporan baru atau menangani kegagalan rilis, ikuti
[SOP deploy, LogActivity, dan rollback](SOP-DEPLOY-ROLLBACK.md).

## Bagaimana laporan diproses?

1. **File tersedia.** Proses transfer menyimpan laporan ke folder server.
   Pastikan transfer selesai sebelum pekerjaan pemrosesan masuk antrean.
2. **Pekerjaan masuk antrean.** Satu catatan di `LogActivity` menyebutkan
   jenis laporan dan tanggal proses. Aplikasi memeriksa antrean secara berkala,
   biasanya setiap 30 detik. Operator tidak perlu memanggil API.
3. **Aplikasi membaca laporan.** Berdasarkan jenis laporan, aplikasi menentukan
   nama file, folder, tabel tujuan, serta kolom yang perlu disimpan.
4. **Aplikasi menyimpan hasil.** Jika minimal satu baris tersimpan dan pembaruan
   status berhasil, aplikasi menandai pekerjaan selesai.
5. **Operator memeriksa hasil.** Cocokkan nama file, tanggal, jumlah rincian,
   dan total nominal per jenis transaksi dengan laporan asli.

Ada juga jalur untuk integrasi aplikasi. Aplikasi pemanggil mengirim permintaan
melalui API untuk membaca file di MinIO. Panduan antrean berikut berlaku untuk
pemrosesan otomatis di server.

## Laporan yang sudah memiliki aturan pembacaan

| Laporan | Yang perlu diperiksa |
| --- | --- |
| Transfer harian penerima | Nomor referensi, rekening tujuan, nominal transfer, dan biaya |
| Bilateral netting antar bank | Kode bank, nama bank lengkap, nilai bruto dan neto hak serta kewajiban |
| Settlement Claim | Nomor klaim, tanggal transaksi, nominal, dan status klaim |
| Rekapitulasi Kewajiban dan Hak | Jumlah rincian dan nominal pada masing-masing bagian laporan |


## Contoh pemeriksaan harian

Untuk tanggal proses 25 Februari 2021, pengaturan tanggal file `-1` berarti
aplikasi mencari laporan sehari sebelumnya, yaitu `Report_rekon_20210224.txt`.
Bila file tidak ditemukan, periksa tanggal pada **nama file** dan foldernya.

Misalnya laporan berisi 169 baris fisik. Ada 72 rincian kewajiban, 72 rincian
hak, serta 25 baris judul, pemisah, baris kosong, dan total. Hasil yang
diharapkan untuk contoh tersebut adalah **144 rincian tersimpan**. Jika hanya
143 yang tersimpan, telusuri rincian yang hilang meskipun status sudah selesai.

## Membaca status dan menentukan tindakan

| Yang terlihat | Arti dan tindakan |
| --- | --- |
| `FlagDone` kosong (`NULL`) | Pekerjaan masih menunggu, sedang berjalan, atau belum berhasil ditandai selesai. Periksa log berdasarkan nomor aktivitas sebelum membuat pekerjaan baru. |
| `FlagDone = 1` | Aplikasi sudah menyimpan data dan menutup pekerjaan. Cocokkan hasil dengan rincian laporan. |
| `inserted` | Jumlah baris yang tersimpan. Bandingkan dengan jumlah rincian yang seharusnya masuk. |
| `skipped` | Jumlah baris yang dilewati. Ini dapat mencakup judul, total, dan rincian yang formatnya tidak cocok. Periksa jika jumlahnya di luar perkiraan. |
| `errors` lebih dari nol | Ada baris bermasalah. Catat selisih dan laporkan ke tim teknis meskipun pekerjaan selesai. |
| Tidak ada rincian tersimpan | Pekerjaan tetap dalam antrean. Pastikan file sudah lengkap dan konfirmasi apakah laporan memang kosong. |

**Jika data sudah ada tetapi status masih kosong**, segera hubungi tim teknis.
Aplikasi dapat mencoba lagi pada pemeriksaan berikutnya. Hindari memicu ulang
pekerjaan karena data bisa tercatat dua kali.

## Informasi untuk tim teknis

Sertakan nomor aktivitas, jenis laporan, tanggal proses, nama file, waktu kejadian,
jumlah rincian yang diharapkan dan yang tersimpan, serta pesan error yang sudah
disamarkan. Jangan sertakan kata sandi, nomor kartu, atau nomor rekening lengkap.
