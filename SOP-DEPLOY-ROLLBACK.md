# SOP Parse Dynamic di Windows Server

Panduan ini untuk worker yang membaca file lokal hasil transfer FTP.py.
Contoh menggunakan **Settlement Claim**. Sesuaikan server, folder, tanggal,
dan identitas laporan dengan lingkungan yang dituju.

| Tujuan | Mulai dari |
| --- | --- |
| Memperbarui aplikasi | [1. Persiapan](#1-persiapan) |
| Mendaftarkan jenis laporan | [3. Parameter laporan](#3-parameter-laporan) |
| Menjalankan laporan harian yang sudah terdaftar | [4. LogActivity](#4-logactivity) |
| Memeriksa hasil | [5. Verifikasi](#5-verifikasi) |
| Mengatasi kegagalan | [6. Rollback](#6-rollback) |

**Jangan membuat aktivitas kedua untuk mengatasi status yang masih kosong.**
Worker memeriksa antrean saat mulai berjalan dan mengulanginya setelah setiap
siklus. Data bisa sudah tersimpan meskipun status belum diperbarui.

## 1. Persiapan

1. **Operator** mencatat tanggal proses, nama file, jumlah rincian dan total
   nominal yang diharapkan. Pastikan transfer selesai dan ukuran file sesuai sumber.
2. **Tim aplikasi** mencatat versi lama dan baru, folder aplikasi, akun yang
   menjalankan worker, serta pengaturan Task Scheduler jika digunakan.
3. **DBA** menyimpan nilai parameter lama, struktur tabel dan jumlah data awal
   untuk file terkait. Jika rilis menyertakan perubahan database, siapkan
   langkah pemulihan perubahan itu sebelum deploy.
4. Simpan folder versi lama beserta executable, `.env`, dan `config/rules`.
   Batasi akses ke cadangan yang memuat kredensial. Jangan mengirim `.env`
   bersama ZIP atau menyalin isinya ke tiket.

Periksa pekerjaan tertunda sebelum memulai atau mengganti worker. Jika
`WORKER_SUB_MODUL` kosong, periksa semua submodul seperti query berikut.

```sql
SELECT [No], DataDate, Modul, SubModul, Entity, FlagDone
FROM LogActivity.dbo.LogActivity
WHERE Modul = N'ATMAlto' AND Entity = N'ParseAlto' AND FlagDone IS NULL
ORDER BY [No];
```

Tunda pergantian versi bila ada proses yang belum diketahui hasilnya.
Catat nomor aktivitas dan periksa tabel tujuan terlebih dahulu.

## 2. Deploy aplikasi

1. Uji versi baru di lingkungan uji dengan file contoh. Dari root proyek di Mac,
   buat dan periksa paket.

   ```sh
   go test ./...
   sh scripts/package-offline.sh
   unzip -t dist/ParseDynamic-Source-Offline.zip
   shasum -a 256 dist/ParseDynamic-Source-Offline.zip
   ```

2. Salin ZIP ke folder rilis baru, misalnya `G:\Deploy\v2`. Di CMD Windows,
   bandingkan hasil berikut dengan SHA-256 dari Mac. Jika berbeda, hentikan
   deploy dan salin ulang paket.

   ```cmd
   cd /d G:\Deploy\v2
   certutil -hashfile ParseDynamic-Source-Offline.zip SHA256
   ```

3. Ekstrak ZIP di folder tersebut. Buka CMD di folder yang berisi `go.mod`.
   Pastikan Go Windows x64 tersedia. Folder `vendor` sudah berisi dependency.

   ```cmd
   cd /d G:\Deploy\v2\parse-dynamic
   go version
   set "GOTOOLCHAIN=local"
   set "GOWORK=off"
   set "GOPROXY=off"
   go build -mod=vendor -trimpath -o parse-dynamic.exe ./cmd/app
   ```

4. Jika build gagal, pertahankan versi lama. Jika berhasil, salin `.env`
   server ke folder baru atau gunakan `.env.example` untuk instalasi pertama.
   Periksa `MODE=worker`, koneksi SQL, filter aktivitas, dan folder mapping
   sesuai [panduan teknis](README-TEKNIS.md#konfigurasi-worker).
5. Cegah Task Scheduler menjalankan ulang versi lama. Tunggu aktivitas berjalan
   selesai, lalu hentikan worker lama. Untuk proses manual gunakan Ctrl+C.
   Periksa proses dengan `tasklist /FI "IMAGENAME eq parse-dynamic.exe"`.
   Pastikan tidak ada worker lain yang menangani antrean yang sama.
6. Periksa parameter di bagian 3. Jika aktivitas sudah tersedia, lewati
   pembuatan aktivitas baru. Jalankan satu worker sesuai bagian 5.

Untuk perubahan JSON saja, cadangkan file lama, uji JSON baru, lalu ganti file
di `WORKER_MAPPING_DIR` saat tidak ada aktivitas terkait yang berjalan.
Worker membaca ulang mapping setiap aktivitas. Perubahan `.env` memerlukan restart.

## 3. Parameter laporan

Gunakan [query pemeriksaan parameter](README-TEKNIS.md#2-periksa-parameter-sql-server).
Harus ada **tepat satu** pasangan aktif untuk Modul, SubModul, dan Entity.
Jika sudah benar, langsung ke bagian 4. Jika belum, periksa masing-masing tabel.

| Pengaturan | Contoh Settlement Claim |
| --- | --- |
| Modul / SubModul / Entity | `ATMAlto` / `Settlement Claim` / `ParseAlto` |
| IDFitur | Gunakan ID fitur yang sudah terdaftar di ParamFitur |
| LocalPath / Filename | `G:\ATMAlto` / `BRI_Settlement_Claim_{%Y%m%d}.txt` |
| LogActivityFilenameDateAdd | `0` untuk tanggal yang sama dengan DataDate |
| TableDestination | `SettlementClaim` |
| FieldFilename / FieldFiledate | `FileName` / `ReportDate` |
| IsFixedCol / HeaderRowSkip / FooterRowSkip | `0` / `0` / `0` |
| TextQualifier / isActive | Kosong / `1` |
| rule_id / mapping | `CLAIM_REPORT` / [CLAIM_REPORT.json](config/rules/CLAIM_REPORT.json) |

Untuk laporan baru, daftarkan nilai tersebut pada
`DataSourceDistributor.dbo.ParamParseFile` melalui prosedur pengelolaan parameter
yang berlaku di server. Gunakan kolom `LogActivityModul`, `LogActivitySubModul`
dan `LogActivityEntity` untuk identitasnya. Worker menggunakan delimiter dari
`ATMAlto.dbo.parse_rule`. Pastikan nama header file cocok dengan JSON.

Contoh berikut hanya untuk **rule yang belum ada**. Jalankan sekali setelah
memeriksa identitas laporan. Jika sudah ada rule lain untuk identitas yang sama,
periksa konfigurasi lama sebelum melanjutkan.

```sql
IF NOT EXISTS (
    SELECT 1 FROM ATMAlto.dbo.parse_rule
    WHERE rule_id = N'CLAIM_REPORT'
       OR (Modul = N'ATMAlto' AND SubModul = N'Settlement Claim'
           AND Entity = N'ParseAlto' AND is_active = 1)
)
BEGIN
    INSERT INTO ATMAlto.dbo.parse_rule
        (Modul, SubModul, Entity, rule_id, has_header, delimiter,
         body_prefix, data_start_index, is_active)
    VALUES
        (N'ATMAlto', N'Settlement Claim', N'ParseAlto', N'CLAIM_REPORT',
         1, N'|', NULL, 0, 1);
END;
```

Ulangi query pemeriksaan. Pastikan database tujuan sesuai `connection_key`
dan skema sesuai `table_schema`. Periksa panjang kolom tabel lama. Worker
hanya memeriksa nama kolom dan tidak memperlebar kolom secara otomatis.

## 4. LogActivity

Jika sistem hulu sudah membuat aktivitas, gunakan nomor yang ada. Langkah
berikut untuk membuat satu aktivitas manual. **Salin satu perintah saja**
sesuai tahap dan submodul. Perintah harian memakai tanggal server SQL saat
dijalankan. Periksa tanggal proses, terutama jika transfer melewati tengah malam.

### Instalasi satu kali oleh DBA

1. Pilih database `LogActivity` di editor SQL. Pastikan `No` dibuat otomatis,
   `DataDateDesc = 1` sesuai kebutuhan, dan `StartDate`, `EndDate`, `TotalData`,
   `FlagDone`, `Note`, serta `DaysCutOff` boleh NULL.
2. Jalankan seluruh [skrip instalasi](scripts/create-logactivity.sql) sebagai
   satu batch. SQL membuat `dbo.usp_ParseDynamic_CreateAltoActivity` tanpa
   membuat aktivitas atau mengganti prosedur yang sudah ada. Jika instalasi
   baru perlu dibatalkan, DBA dapat menghapus prosedur ini setelah memastikan
   tidak ada pemanggil aktif. Data aktivitas tetap tersimpan.
3. Gunakan akun operator dengan izin menjalankan prosedur serta membaca
   parameter lintas database. Gunakan sesi autocommit tanpa transaksi terbuka.

### Cek sebelum menyimpan

Tanpa `@Simpan`, prosedur hanya menampilkan pratinjau. Contoh Settlement Claim
menampilkan tanggal proses, aktivitas yang ada, rule, dan tanggal file.

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Settlement Claim', N'ParseAlto';
```

Periksa apakah tanggal dan parameter cocok. Prosedur menolak duplikasi
Modul, SubModul, Entity dan DataDate, termasuk aktivitas yang sudah selesai.
Untuk parsing, harus ada tepat satu pasangan parameter aktif dengan IsFixedCol 0.
Periksa konfigurasi FTP.py secara terpisah untuk tahap transfer.

### Ambil file dengan GetFTPAlto

Lewati tahap ini jika file sudah tersedia. Pilih satu perintah.

**Bilateral Netting Antar Bank**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Bilateral Netting Antar Bank', N'GetFTPAlto', @Simpan = 1;
```

**Settlement Claim**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Settlement Claim', N'GetFTPAlto', @Simpan = 1;
```

**Settlement Claim GF**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Settlement Claim GF', N'GetFTPAlto', @Simpan = 1;
```

**Alto Rekapitulasi**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Alto Rekapitulasi', N'GetFTPAlto', @Simpan = 1;
```

### Baca file dengan ParseAlto

Pastikan transfer selesai dan file lengkap di LocalPath. Worker tidak memeriksa
status FTP. Periksa target sesuai bagian 5 sebelum membuat aktivitas.
Pilih satu perintah dan catat `ActivityNo` yang dikembalikan.

**Bilateral Netting Antar Bank**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Bilateral Netting Antar Bank', N'ParseAlto', @Simpan = 1;
```

**Settlement Claim**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Settlement Claim', N'ParseAlto', @Simpan = 1;
```

**Settlement Claim GF**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Settlement Claim GF', N'ParseAlto', @Simpan = 1;
```

**Alto Rekapitulasi**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Alto Rekapitulasi', N'ParseAlto', @Simpan = 1;
```

**Transfer - Issuer Alto - Beneficiary BRI**

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity N'Transfer - Issuer Alto - Beneficiary BRI', N'ParseAlto', @Simpan = 1;
```

### Tanggal proses khusus

Untuk tanggal selain hari ini, isi `@DataDate` pada pemanggilan. Contoh ini
hanya menampilkan pratinjau untuk 14 Desember 2026. Tambahkan
`, @Simpan = 1` sebelum tanda titik koma untuk menyimpan jika belum ada.

```sql
EXEC LogActivity.dbo.usp_ParseDynamic_CreateAltoActivity
    N'Settlement Claim', N'ParseAlto', @DataDate = '20261214';
```

Jika offset +1, tanggal proses tersebut menghasilkan tanggal file 15 Desember.
Tanggal kedua tahap bisa berbeda. Contoh Bilateral Netting menggunakan
11 November 2026 untuk FTP dan 12 November 2026 untuk parsing.

## 5. Verifikasi

Jika worker sudah berjalan, pantau log. Untuk deploy baru, jalankan
`parse-dynamic.exe` dari folder versi baru **atau** gunakan Task Scheduler.
Isi **Program/script** dengan path executable dan **Start in** dengan folder
aplikasi yang memuat `.env`. Gunakan satu cara saja. Worker langsung memeriksa
antrean, lalu menunggu sesuai `WORKER_POLL_INTERVAL` setelah setiap siklus.

Contoh pemeriksaan untuk Settlement Claim. Ganti nomor aktivitas, database,
tabel, nama file, dan tanggal sesuai hasil pratinjau. Gunakan koneksi target
untuk query kedua jika server tujuan berbeda.

```sql
SELECT [No], DataDate, Modul, SubModul, Entity, FlagDone
FROM LogActivity.dbo.LogActivity WHERE [No] = 2252465;

SELECT COUNT_BIG(*) AS JumlahRincian, SUM(nominal_claim) AS TotalNominalKlaim
FROM ATMAlto.dbo.SettlementClaim
WHERE FileName = N'BRI_Settlement_Claim_20261215.txt'
  AND ReportDate = '20261215';
```

Jika tabel baru belum ada, pastikan `create_if_not_exists` aktif dan akun
berizin membuat tabel. Jalankan pemeriksaan isi setelah tabel tersedia.

- [ ] Log menunjukkan nomor aktivitas, rule, dan file yang benar.
- [ ] `FlagDone = 1` dan jumlah rincian sesuai dengan `inserted` serta laporan.
- [ ] Seluruh baris `skipped` dapat dijelaskan dan `errors = 0`.
- [ ] Total nominal cocok dengan sumber. Tidak ada duplikasi akibat pemrosesan ulang.
- [ ] Hanya satu worker melayani cakupan ini dan jadwal normal sudah dipulihkan.

Jika pemeriksaan gagal, tahan rilis dan ikuti langkah pemulihan berikut.

## 6. Rollback

**Hentikan pengambilan pekerjaan baru** jika versi baru gagal berjalan,
salah memilih file atau tabel, menghasilkan duplikasi, atau hasil rekonsiliasi
berbeda. Cegah restart otomatis dan hentikan worker terkait. Simpan log dan
catat semua nomor aktivitas yang diproses sejak pergantian versi.

| Kondisi | Tindakan |
| --- | --- |
| Build gagal sebelum pergantian | Tetap gunakan versi lama. Tidak ada data yang diproses oleh build baru. |
| Gagal sebelum commit dan target terkonfirmasi kosong untuk file itu | Perbaiki penyebab, pulihkan versi lama bila perlu, lalu gunakan aktivitas yang masih pending. |
| `FlagDone` kosong tetapi data sudah ada atau hasil commit belum jelas | Jangan restart dulu. Cocokkan data dengan sumber. Jika lengkap, minta DBA menyelaraskan status untuk nomor aktivitas tersebut tanpa mengimpor ulang. |
| `FlagDone = 1` tetapi data kurang, salah, atau ganda | Pisahkan dampak per file dan tanggal. DBA memulihkan data terdampak dari cadangan atau melalui skrip koreksi yang telah diperiksa. Rekonsiliasi ulang sebelum membuka antrean. |

### Memulihkan versi aplikasi

1. Kembalikan executable, `.env`, dan mapping sebagai satu versi dari folder
   lama. Untuk rollback mapping saja, kembalikan JSON yang dicadangkan.
2. Jika parameter berubah, pulihkan nilai lama sesuai catatan sebelum rilis.
   Periksa kembali pasangan parameter aktif. Pastikan antrean yang tersisa
   kompatibel dengan versi lama.
3. Kembalikan **Program/script** dan **Start in** ke folder lama atau jalankan
   executable lama secara manual. Mulai hanya setelah status dan data cocok.
4. Ulangi bagian 5, pantau setidaknya satu siklus berikutnya, dan periksa
   bahwa jumlah data file yang sudah selesai tidak bertambah.

### Memulihkan data

Rollback aplikasi tidak membatalkan data yang telah di-commit. Pembuatan
tabel juga dilakukan sebelum transaksi insert. Jangan langsung menghapus tabel,
mengosongkan tabel, atau mereset `FlagDone`.

Untuk pemrosesan ulang, DBA perlu memastikan baris yang terdampak dapat
diidentifikasi secara unik dan salinannya tersimpan. Jika nama file dan tanggal
tidak cukup, hentikan koreksi sampai sumber data dapat dibedakan. Setelah data
lama ditangani dan target diverifikasi, gunakan satu aktivitas yang disepakati
untuk pemrosesan ulang. Hindari membuat aktivitas baru sekaligus membuka kembali
aktivitas lama.

## 7. Catatan serah terima

Catat waktu, operator, versi sebelum dan sesudah, hash paket, nomor aktivitas,
rule, tanggal proses, nama file, jumlah rincian, total nominal, hasil verifikasi,
dan tindakan rollback bila ada. Samarkan data sensitif pada bukti log.
