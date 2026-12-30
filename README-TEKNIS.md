# Parse Dynamic | Panduan teknis

Untuk memahami tujuan job dan memeriksa hasil laporan, baca
[panduan bisnis dan operasional](README.md).

| Kebutuhan | Bagian |
| --- | --- |
| Merilis versi, membuat LogActivity, atau memulihkan versi lama | [SOP deploy dan rollback](SOP-DEPLOY-ROLLBACK.md) |
| Menyiapkan server baru | [Build offline di Windows](#build-offline-di-windows) |
| Menghubungkan SQL Server | [Konfigurasi koneksi](#konfigurasi-koneksi) |
| Menambah laporan ke antrean otomatis | [Konfigurasi worker](#konfigurasi-worker) |
| Menentukan cara membaca kolom | [Aturan pembacaan](#aturan-pembacaan) |
| Mengirim file dari MinIO | [API HTTP](#api-http) |
| Menelusuri kegagalan | [Diagnosis](#diagnosis) |

## Pilih mode

Aplikasi membaca file teks baris demi baris. Pilih satu mode per proses di
`.env`, lalu jalankan aplikasi dari folder yang berisi file tersebut.

| MODE | Pemicu | Sumber | Asal mapping kolom |
| --- | --- | --- | --- |
| `worker` atau `scheduler` | Pemeriksaan berkala atas LogActivity | File lokal hasil FTP.py | File JSON di server |
| `http` (bawaan) | `POST /parse` | Objek MinIO melalui HTTP | Isi permintaan JSON |

Kedua nama mode otomatis menjalankan worker yang sama. Worker tidak login FTP
dan tidak menyediakan endpoint untuk menjalankan job lokal.

## Konfigurasi koneksi

Gunakan `.env.example` sebagai template. Isi `DB_HOST`, `DB_PORT` (bawaan 1433),
`DB_USER`, `DB_PASSWORD`, dan `DB_NAME`. Nilai `RULE_DB_*` yang terisi
menggantikan masing-masing nilai `DB_*`. Variabel proses yang sudah ditetapkan
mendahului nilai di `.env`. Mulai ulang aplikasi setelah mengubah konfigurasi ini.

Worker mengakses tiga database dengan nama lengkap pada server koneksi utama.
Pastikan akun dapat membaca parameter dan aktivitas, memperbarui status,
serta menulis ke target. Pembuatan tabel otomatis memerlukan izin pembuatan
tabel pada database dan skema tujuan.

| Kondisi | Koneksi untuk hasil parsing |
| --- | --- |
| `target.connection_key` kosong | Sama dengan koneksi utama, termasuk nama database |
| Key terisi dan `TARGET_CONNECTION_KEYS` kosong | Key menjadi nama database pada server utama dengan akun yang sama |
| Key terisi dan daftar koneksi terisi | Key harus terdaftar. Gunakan `TARGET_<KEY>_HOST`, `PORT`, `USER`, `PASSWORD`, dan `DATABASE` dengan awalan yang sama seperti di `.env.example`. |

Contoh untuk menulis ke database `ATMAlto` di server utama, kosongkan
`TARGET_CONNECTION_KEYS` dan gunakan `"connection_key": "ATMAlto"`.
Key `ALTO` dalam kondisi ini akan membuka database bernama `ALTO`.

## Konfigurasi worker

### 1. Tentukan aktivitas yang dipantau

```env
MODE=worker
WORKER_POLL_INTERVAL=30s
WORKER_MODUL=ATMAlto
WORKER_SUB_MODUL=Settlement Claim
WORKER_ENTITY=ParseAlto
WORKER_MAPPING_DIR=./config/rules
WORKER_LOCAL_ROOT=G:/ATMAlto
```

Contoh ini hanya memproses Settlement Claim. Kosongkan `WORKER_SUB_MODUL`
untuk memproses seluruh submodul dalam modul dan entitas tersebut. Worker
mengambil aktivitas dengan `FlagDone IS NULL` berdasarkan urutan `No`.
Kegagalan satu aktivitas tidak menghentikan pemrosesan aktivitas lain dalam siklus itu.

Jalankan satu worker untuk setiap cakupan aktivitas. Hindari tumpang tindih
antara worker semua submodul dan worker khusus satu submodul.

### 2. Periksa parameter SQL Server

| Tabel | Fungsi |
| --- | --- |
| `LogActivity.dbo.LogActivity` | Menentukan nomor aktivitas, tanggal proses, dan status |
| `DataSourceDistributor.dbo.ParamParseFile` | Menentukan lokasi file, nama tabel, kolom metadata, dan baris yang dilewati |
| `ATMAlto.dbo.parse_rule` | Menentukan rule_id, pemisah, header, awalan data, dan posisi awal |

Periksa pasangan parameter dengan query baca berikut. Sesuaikan tiga filter
dengan satu aktivitas yang akan diproses. Hasilnya harus tepat satu baris.

```sql
SELECT p.ID, p.LocalPath, p.Filename, p.TableDestination, p.IsFixedCol,
       p.FieldFilename, p.FieldFiledate, p.LogActivityFilenameDateAdd,
       p.HeaderRowSkip, p.FooterRowSkip, p.TextQualifier,
       r.rule_id, r.has_header, r.delimiter, r.body_prefix, r.data_start_index
FROM DataSourceDistributor.dbo.ParamParseFile AS p
JOIN ATMAlto.dbo.parse_rule AS r
  ON r.Modul = p.LogActivityModul
 AND r.SubModul = p.LogActivitySubModul
 AND r.Entity = p.LogActivityEntity
WHERE p.LogActivityModul = N'ATMAlto'
  AND p.LogActivitySubModul = N'Settlement Claim'
  AND p.LogActivityEntity = N'ParseAlto'
  AND p.isActive = 1 AND r.is_active = 1;
```

### 3. Pastikan file tersedia

Jalankan worker pada server yang dapat membaca `LocalPath`. Jika
`WORKER_LOCAL_ROOT` diisi, folder tersebut harus ada dan membatasi lokasi
yang boleh dibaca. Kosongkan jika tidak memerlukan batas folder tambahan.
Selesaikan transfer sebelum membuat aktivitas parsing.

Tanggal file dihitung dari `DataDate` ditambah `LogActivityFilenameDateAdd`
dalam hari. Worker memakai tanggal ini pada `LocalPath`, `Filename`, dan
kolom tanggal file. Pola mendukung `%Y`, `%y`, `%m`, dan `%d`.
Misalnya tanggal proses 25 Februari 2021 dengan offset `-1` mengubah
`Report_rekon_{%Y%m%d}.txt` menjadi `Report_rekon_20210224.txt`.

### 4. Siapkan mapping JSON

Simpan satu file `<rule_id>.json` di `WORKER_MAPPING_DIR`. Gunakan huruf,
angka, garis bawah, atau tanda hubung untuk ID. Berikut contoh mapping lengkap di proyek.

- [Settlement Claim](config/rules/CLAIM_REPORT.json) menggunakan nama header.
- [Transfer harian](config/rules/DAILY_TRANSFER_BENEFICIARY.json) menggunakan urutan dan pola nilai.
- [Bilateral netting](config/rules/BILATERAL_NETTING_ANTAR_BANK.json) menggabungkan nama bank.
- [Rekap Kewajiban dan Hak](config/rules/REKAPITULASI_KEWAJIBAN_HAK.json) memuat kedua bagian tanpa menyimpan kode bagian.

`table_name` selalu diganti dengan `ParamParseFile.TableDestination`.
`system_columns.file_name` dan `system_columns.file_date` selalu diganti dengan
`FieldFilename` dan `FieldFiledate`. Isi string kosong pada tabel parameter bila
kolom sistem tersebut tidak dipakai. `connection_key`, `table_schema`,
`created_at`, dan seluruh mapping kolom tetap berasal dari JSON. Worker
membaca ulang JSON untuk setiap aktivitas. Setelah mengubah mapping, Anda
tidak perlu memulai ulang aplikasi.

Jika `target.create_if_not_exists` bernilai `true`, aplikasi membuat tabel yang
belum tersedia berdasarkan mapping. Pada tabel yang sudah ada, aplikasi hanya
memeriksa nama kolom. Periksa sendiri tipe, panjang, dan izin NULL sebelum
mengubah mapping. Aplikasi tidak mengubah struktur tabel lama.

## Aturan pembacaan

Gunakan `IsFixedCol = 0`. Worker menolak `IsFixedCol = 1`. Panjang input
digunakan untuk validasi dan tidak menentukan posisi potong karakter.

| Pengaturan | Cara kerja |
| --- | --- |
| `HeaderRowSkip`, `FooterRowSkip` | Melewati sejumlah baris fisik di awal dan akhir file. Pertahankan baris nama kolom jika ingin mencocokkan header. |
| `delimiter` di parse_rule | Gunakan pemisah yang ada di file, misalnya `;` atau `\|`. Satu spasi mengaktifkan mode whitespace. |
| `TextQualifier` | Menghapus pembungkus nilai setelah pemisahan. Pemisah di dalam tanda kutip tetap dapat memecah nilai. |
| `has_header = 1` | Isi `source_header` di semua kolom untuk mencari nama header dalam satu baris. Urutan boleh berbeda. Jika ada nama yang tidak diisi, parser memakai indeks. |
| `body_prefix` | Jika diisi, nilai pertama setelah pemisahan harus sama dengan awalan ini. |
| `data_start_index` | Jumlah nilai awal yang dilewati setelah memeriksa awalan. Untuk `D\|009\|BNI`, gunakan awalan `D` dan indeks awal 1 agar kolom pertama berisi `009`. |
| `source_index` | Urutan mulai dari 0. Pada pemisah biasa, posisi kosong tetap dipertahankan. |
| `source_length` dan `length` | Yang pertama memeriksa panjang input secara tepat. Yang kedua menentukan kapasitas kolom teks saat tabel dibuat. |
| `source_pattern` | Pola sederhana seperti `angka=3` atau ekspresi reguler seperti `^[A-Za-z0-9]{1,8}$`. Gunakan tipe string untuk mempertahankan nol di depan. |
| `nullable` | Nilai kosong boleh menjadi NULL jika bernilai `true`. Baris tanpa nilai yang dapat disimpan dilewati. |

### Membaca laporan dengan pemisah spasi

Jika pemisah berupa spasi dan mapping memakai indeks, satu atau beberapa
spasi berturut-turut dihitung sebagai satu pemisah. Parser memeriksa nilai
pertama. Jika nilainya tidak sesuai dengan kolom pertama, parser melewati
baris itu tanpa mengisi `first_skip_reason`.

Setelah nilai pertama cocok, parser mencari nilai berikutnya sesuai urutan
`source_index`. Misalnya, untuk dua kolom angka enam digit, baris
`900276 / 000537` menghasilkan `900276` dan `000537`. Parser melewati `/`.

Jika nilai tidak cocok dengan kolom opsional tetapi cocok dengan kolom
berikutnya, kolom opsional dapat menjadi `NULL`. Jika kolom wajib tidak
ditemukan, parser melewati baris itu. Gunakan pola yang berbeda untuk kolom
berurutan jika memungkinkan. Spasi saja tidak menunjukkan kolom mana yang kosong.

Untuk menggabungkan dua indeks berurutan ke satu kolom, isi `source_joiner`
dengan indeks kedua. Parser menggabungkannya memakai satu spasi. Contoh berikut
menghasilkan `transaction_type = "PMT CA"`.

```json
{
  "source_index": 10,
  "source_joiner": "11",
  "source_length": 6,
  "source_pattern": "huruf=6",
  "target_column": "transaction_type",
  "data_type": "string",
  "length": 6,
  "nullable": false
}
```

Indeks 11 sudah dipakai oleh kolom tersebut. Lanjutkan mapping berikutnya
dengan `source_index: 12`.

Untuk kolom string dengan jumlah kata bervariasi, gunakan
`"source_joiner": "auto"` pada mapping berbasis indeks dengan pemisah spasi. Parser
menggabungkan kata dengan satu spasi sampai token pertama yang cocok dengan
kolom berikutnya. Pilih pola pembatas yang jelas, misalnya nominal dengan
dua angka desimal setelah nama bank. Jika kolom auto terakhir, seluruh sisa
baris digabungkan. Dua kolom auto tidak boleh bersebelahan.

Pada `BILATERAL_NETTING_ANTAR_BANK`, indeks 2 menjadi `nama_bank` dan
indeks 3–6 adalah empat nominal. Tabel yang sudah ada tidak diubah otomatis.
Pastikan kapasitas `nama_bank` cukup dan kolom lama `nama_bank_2` sampai `nama_bank_4`
boleh kosong. Data lama tidak digabungkan secara otomatis.

### Batas pemrosesan

Atur melalui environment untuk kedua mode. Jangan masukkan ke payload API.

- `SKIP_EMPTY_LINE=true` melewati baris kosong.
- `FILE_PROCESSING_MAX_LINE_BYTES=10485760` menetapkan batas pembacaan per baris.
- `MAX_ERROR_COUNT=5` pada template menghentikan proses saat hitungan error
  mencapai lima. Tanpa pengaturan, batasnya nol (tidak dibatasi). Baris yang
  dilewati karena pola whitespace tidak cocok tidak menambah hitungan ini.

## API HTTP

Gunakan `MODE=http` dan `HTTP_PORT=8080`. Isi `MINIO_BASE_URL`,
`MINIO_BUCKET_NAME` dan `MINIO_CONNECT_TIMEOUT` (bawaan 30 detik).
Pastikan objek dapat dibaca lewat URL gateway. Contoh ini mengasumsikan
rule `QRIS_TAP` aktif dan tabel tujuan sudah memiliki kolom yang diperlukan.

```http
POST /parse
Content-Type: application/json
```

```json
{
  "request_id": "IMPORT-20261208-0001",
  "rule_id": "QRIS_TAP",
  "final_minio_path": "incoming/2026/12",
  "final_file_name": "qris_20261208.txt",
  "file_date": "2026-12-08",
  "target": {
    "connection_key": "RECON",
    "table_schema": "dbo",
    "table_name": "QRT_RECON_ACQ",
    "create_if_not_exists": false
  },
  "system_columns": {
    "created_at": "created_at",
    "file_name": "FileName",
    "file_date": "FileDate"
  },
  "column_mapping": [
    {
      "source_index": 0,
      "target_column": "terminal_id",
      "data_type": "string",
      "nullable": true
    }
  ]
}
```

Contoh tersebut membaca objek berikut.

```text
<MINIO_BASE_URL>/<MINIO_BUCKET_NAME>/incoming/2026/12/qris_20261208.txt
```


Berikut contoh respons ketika delapan baris tersimpan.

```json
{
  "request_id": "IMPORT-20261208-0001",
  "status": "SUCCESS",
  "summary": {
    "total_lines": 10,
    "inserted_rows": 8,
    "skipped_rows": 2,
    "error_rows": 0
  }
}
```

Periksa `summary.inserted_rows` meskipun respons menunjukkan `SUCCESS`.
HTTP dapat berhasil dengan nol baris. Worker akan membiarkan aktivitas
tersebut dalam antrean.

## Diagnosis

Cari nomor aktivitas di log. Berikut contoh log penyelesaian untuk satu laporan.

```text
activity 2252465 completed: submodule="Settlement Claim" rule=CLAIM_REPORT file=BRI_Settlement_Claim_20261215.txt inserted=9 skipped=7 errors=0
```

| Gejala | Pemeriksaan pertama |
| --- | --- |
| Aktivitas tidak muncul | Periksa `FlagDone IS NULL`, tiga filter worker, dan koneksi SQL. |
| `no active` atau `ambiguous configuration` | Jalankan query pada bagian konfigurasi worker. Cari pasangan yang hilang atau ganda. |
| `open local file` | Periksa tanggal setelah offset, folder, nama file, dan hak baca akun worker. |
| `file header does not match column_mapping` | Periksa pemisah, ejaan setiap header di JSON, dan jumlah baris awal yang dilewati. |
| `without inserted rows` | Bandingkan satu baris asli dengan pola kolom pertama, awalan, indeks awal, dan kolom wajib. |
| `String or binary data would be truncated` | Bandingkan panjang nilai dengan kapasitas kolom tabel aktual, termasuk nama file. Mengubah `length` di JSON tidak memperlebar tabel lama. |
| `mark LogActivity ... done after parse commit` | Hentikan percobaan ulang untuk aktivitas tersebut. Periksa data yang sudah tersimpan dan status aktivitas sebelum melanjutkan. |

Error fatal sebelum commit membatalkan transaksi insert. Setelah commit,
worker memperbarui `FlagDone` secara terpisah jika minimal satu baris
tersimpan. Jika pembaruan status gagal, pemrosesan berikutnya berisiko
menggandakan data. Cocokkan nama file, tanggal, jumlah rincian, dan total
sebelum memutuskan untuk memproses ulang.

## Deployment Windows x64

Untuk mengirim source dan membangun aplikasi di server, ikuti
[langkah build offline di Windows](#build-offline-di-windows).
Jika ingin membuat executable Windows langsung di Mac, jalankan dari root project.

```sh
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o dist/ParseDynamic/parse-dynamic.exe ./cmd/app
```

Salin `parse-dynamic.exe` dan folder `config/rules` ke folder aplikasi di server.
Ikuti langkah 4 dan 5 di bawah untuk mengatur `.env` dan menjalankan worker.
Untuk Task Scheduler, isi **Start in** dengan folder aplikasi,
gunakan akun dengan akses baca ke `G:\ATMAlto` dan
hindari menjalankan dua instance pada saat bersamaan.

## Build offline di Windows

### 1. Buat ZIP di Mac

Pastikan Go dan `zip` tersedia. Buka Terminal di root project yang berisi
`go.mod`. Jika dependency belum tersedia di cache Go, Mac memerlukan akses
untuk mengunduhnya.

```sh
sh scripts/package-offline.sh
unzip -t dist/ParseDynamic-Source-Offline.zip
```

Script menjalankan `go mod vendor` dan membuat ulang
`dist/ParseDynamic-Source-Offline.zip`. ZIP berisi source Go, `go.mod`,
`go.sum`, `vendor/`, `config/rules/*.json`, `.env.example`, dan kedua README.
File `.env` asli dan executable tidak disertakan.

### 2. Salin dan ekstrak ZIP di Windows Server

Salin ZIP ke server dan pastikan ukuran file dalam byte sama dengan di Mac.
Ekstrak ke folder baru, misalnya `G:\Deploy`. ZIP sudah memiliki folder
`parse-dynamic`. Buka CMD dan sesuaikan lokasi berikut dengan hasil ekstraksi.

```cmd
cd /d G:\Deploy\parse-dynamic
dir go.mod
dir vendor\modules.txt
go version
```

Pastikan kedua file ditemukan dan Go untuk Windows x64 sudah terpasang
sesuai versi minimum di `go.mod` (saat ini 1.21.13).

### 3. Build tanpa internet di Windows Server

Jalankan di jendela CMD yang sama. Go membaca dependency dari `vendor`
sehingga tidak perlu menjalankan `go mod download` di server.

```cmd
set "GOTOOLCHAIN=local"
set "GOWORK=off"
set "GOPROXY=off"
go build -mod=vendor -trimpath -o parse-dynamic.exe ./cmd/app
```

### 4. Siapkan konfigurasi worker

Gunakan kembali `.env` server di folder yang sama dengan `parse-dynamic.exe`.
Untuk instalasi baru, salin template lalu isi koneksi SQL Server dan
identitas activity sesuai konfigurasi server.

```cmd
if not exist .env copy .env.example .env
notepad .env
```

Lihat [konfigurasi koneksi](#konfigurasi-koneksi) dan [konfigurasi worker](#konfigurasi-worker).
Ubah `MODE=http` menjadi `MODE=worker`. Pastikan `WORKER_MAPPING_DIR=./config/rules`
dan file `config/rules/<rule_id>.json` tersedia untuk setiap rule aktif.

### 5. Jalankan worker

Hentikan worker lama untuk activity yang sama sebelum menjalankan versi baru.
Dari folder aplikasi, jalankan perintah berikut.

```cmd
parse-dynamic.exe
```

Periksa log untuk memastikan worker berjalan dan memantau activity yang sesuai.
Jika hanya mapping JSON yang berubah, cukup perbarui file terkait di
`WORKER_MAPPING_DIR`. Worker membacanya kembali saat memproses activity berikutnya.

## Menjalankan pengujian

```bash
go test -race ./...
```
