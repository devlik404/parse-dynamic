# Parser Engine

Service memproses file per baris berdasarkan rule aktif di SQL Server, lalu
menyimpan hasilnya ke tabel dan database target. Sumber file bergantung pada
mode: MinIO untuk endpoint HTTP, atau file lokal untuk worker/scheduler.

File dibaca sebagai stream dan tidak dimuat seluruhnya ke memory.

## Konfigurasi

```env
MODE=http
HTTP_PORT=8080

MINIO_BASE_URL=http://minio:9000
MINIO_BUCKET_NAME=incoming-files
MINIO_CONNECT_TIMEOUT=30s
FILE_PROCESSING_MAX_LINE_BYTES=10485760

WORKER_POLL_INTERVAL=30s
WORKER_MODUL=ATMAlto
WORKER_SUB_MODUL=
WORKER_ENTITY=ParseAlto
WORKER_MAPPING_DIR=./config/rules
WORKER_LOCAL_ROOT=

RULE_DB_HOST=localhost
RULE_DB_PORT=1433
RULE_DB_USER=user
RULE_DB_PASSWORD=secret
RULE_DB_NAME=ParamDynamic

TARGET_CONNECTION_KEYS=
```

`MINIO_BASE_URL` mengikuti pola HTTP gateway yang digunakan oleh `cashrecon-sch-parse-file-qris-tap`. Bucket dan object harus dapat dibaca melalui URL tersebut.

Jika `TARGET_CONNECTION_KEYS` kosong, `target.connection_key` pada request dipakai sebagai nama database tujuan dengan server dan kredensial `RULE_DB_*`. Isi registry target hanya jika tujuan memakai server atau kredensial berbeda.

Jika `target.connection_key` juga kosong, target menggunakan database rule yang sama (`RULE_DB_NAME`/`DB_NAME`).

## Endpoint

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

Object yang dibaca pada contoh tersebut adalah:

```text
<MINIO_BASE_URL>/<MINIO_BUCKET_NAME>/incoming/2026/12/customer_20261208.txt
```

`MAX_ERROR_COUNT` dan `SKIP_EMPTY_LINE` selalu diambil dari environment dan tidak diterima melalui payload request.

### Pencocokan delimiter whitespace

Jika nilai `delimiter` pada rule berupa spasi, parser merangkum satu atau lebih
whitespace menjadi token. `source_index` menentukan urutan schema, bukan posisi
mutlak token pada baris. Token pertama harus cocok dengan field schema pertama
agar baris dianggap sebagai body. Setelah itu parser mencari maju untuk setiap
field dan melewati token asing yang tidak cocok, misalnya `/` pada
`900276 / 000537`.

Field nullable akan menjadi `NULL` jika token saat ini sudah cocok dengan field
schema setelahnya. Field required yang tidak ditemukan sampai akhir baris
membuat baris tersebut di-skip. Baris yang gagal pada field schema pertama,
seperti judul, header, total, atau `NOTE:`, di-skip tanpa dicatat sebagai
`first_skip_reason`.

Untuk menggabungkan dua index berurutan ke satu kolom, isi `source_joiner`
dengan index kedua. Parser menggabungkannya memakai satu spasi. Contoh berikut
menghasilkan `transaction_type = "PMT CA"`:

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

Index yang disebut oleh `source_joiner` sudah dikonsumsi oleh kolom tersebut
dan tidak boleh mempunyai `column_mapping` tersendiri. Mapping berikutnya pada
contoh dimulai dari `source_index: 12`.

Untuk kolom string dengan jumlah kata bervariasi, gunakan
`"source_joiner": "auto"` pada mapping whitespace berbasis index. Parser
menggabungkan kata dengan satu spasi sampai token pertama yang cocok dengan
kolom berikutnya. Pilih pola pembatas yang jelas, misalnya nominal dengan
dua angka desimal setelah nama bank. Jika kolom auto terakhir, seluruh sisa
baris digabungkan. Dua kolom auto tidak boleh bersebelahan.

Pada `BILATERAL_NETTING_ANTAR_BANK`, index 2 menjadi `nama_bank` dan
index 3–6 adalah empat nominal. Tabel yang sudah ada tidak diubah otomatis.
Pastikan kapasitas nama_bank cukup dan kolom lama nama_bank_2 sampai nama_bank_4
boleh kosong. Data lama tidak digabungkan secara otomatis.

Respons berhasil:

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

## Mode worker/scheduler

Tidak ada endpoint khusus untuk job lokal. Set `MODE=worker` atau
`MODE=scheduler`; keduanya menjalankan polling internal yang sama. Worker:

1. mengambil semua baris `LogActivity.dbo.LogActivity` dengan `FlagDone IS NULL` sesuai filter, berurutan berdasarkan `No`;
2. mengambil parameter aktif dari `DataSourceDistributor.dbo.ParamParseFile`
   dan rule hasil join dari `ATMAlto.dbo.parse_rule`;
3. membaca `system_columns`, target, dan `column_mapping` dari file JSON;
4. membuka file hasil FTP.py dari `ParamParseFile.LocalPath` dan `Filename`;
5. memeriksa tabel tujuan, mem-parse dan commit data; lalu
6. mengubah `FlagDone = 1`.

Worker membaca file lokal tanpa request HTTP. Jika tabel tujuan belum ada,
worker membuatnya dari mapping hanya jika `target.create_if_not_exists`
bernilai `true`. Jika opsi kosong atau `false`, tabel harus sudah tersedia.
Untuk tabel yang sudah ada, worker memeriksa nama kolom sebelum insert.

Nama file mapping adalah `<rule_id>.json` di `WORKER_MAPPING_DIR`. Contoh
`config/rules/BRI_TRANSFER_BEN.json`:

```json
{
  "rule_id": "BRI_TRANSFER_BEN",
  "target": {
    "connection_key": "ALTO",
    "table_schema": "dbo",
    "create_if_not_exists": false
  },
  "system_columns": {
    "created_at": "created_at"
  },
  "column_mapping": [
    {
      "source_index": 0,
      "source_length": 8,
      "source_pattern": "alfanumerik=8",
      "target_column": "terminal_no",
      "data_type": "string",
      "length": 8,
      "nullable": false
    }
  ]
}
```

`table_name` selalu diganti dengan `ParamParseFile.TableDestination`.
`system_columns.file_name` dan `system_columns.file_date` selalu diganti dengan
`FieldFilename` dan `FieldFiledate`; isi string kosong pada tabel parameter bila
kolom sistem tersebut tidak dipakai. `connection_key`, `table_schema`,
`created_at`, dan seluruh mapping kolom tetap berasal dari JSON. File JSON
dibaca ulang setiap ada activity, sehingga perubahan mapping tidak memerlukan
restart process.

Jalankan worker pada server Windows tempat FTP.py menyimpan laporan.
Worker membaca file langsung, tanpa login FTP atau menyalin file. Pastikan
activity parsing baru tersedia setelah transfer selesai. LocalPath dan Filename
mendukung pola tanggal yang sama. Jika WORKER_LOCAL_ROOT diisi, folder tersebut
harus sudah ada dan membatasi direktori yang boleh dibaca.

### Deployment Windows x64

Build dari root project:

```sh
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o dist/ParseDynamic/parse-dynamic.exe ./cmd/app
```

Salin isi deploy/windows dan folder config/rules ke folder aplikasi dengan
struktur yang sama. Salin worker.env.example menjadi .env lalu isi koneksi SQL.
Jalankan run-worker.cmd agar direktori kerja mengarah ke folder aplikasi.
Untuk Task Scheduler gunakan akun dengan akses baca ke G:\ATMAlto dan
hindari menjalankan dua instance pada saat bersamaan.

Rule yang dipakai job harus mempunyai identitas flow yang sama:

```sql
UPDATE ATMAlto.dbo.parse_rule
SET
    Modul = N'ATMAlto',
    SubModul = N'Alto',
    Entity = N'ParseAlto'
WHERE rule_id = N'BRI_TRANSFER_BEN';
```

Contoh `Filename = Report_rekon_{%Y%m%d}.txt`, `DataDate = 2021-02-25`, dan
`LogActivityFilenameDateAdd = -1` menghasilkan
`Report_rekon_20210224.txt`. Format tanggal yang didukung adalah `%Y`, `%y`,
`%m`, dan `%d`.

Jika tidak ada row yang berhasil di-insert atau terjadi error sebelum commit,
`FlagDone` tetap `NULL`. `IsFixedCol = 1` saat ini ditolak secara eksplisit
karena mapping belum memiliki posisi awal karakter untuk fixed-width. Jalankan
satu replica worker untuk satu kombinasi Modul/SubModul/Entity agar activity
yang sama tidak diproses bersamaan.

## Build offline di Windows

Di mesin pengembang dengan dependency Go tersedia, jalankan
`sh scripts/package-offline.sh`. Salin `dist/ParseDynamic-Source-Offline.zip`
ke server dan ekstrak. Paket menyertakan source, mapping JSON, contoh konfigurasi,
dan dependency di folder vendor. Go harus sudah terinstal di server.

Buka CMD di folder hasil ekstraksi yang berisi go.mod dan jalankan:

```cmd
set "GOTOOLCHAIN=local"
set "GOWORK=off"
set "GOPROXY=off"
go build -mod=vendor -trimpath -o parse-dynamic.exe ./cmd/app
```

Gunakan .env server yang sudah ada atau salin .env.example ke .env dan
sesuaikan MODE=worker, identitas activity, dan koneksi SQL sebelum menjalankan
`parse-dynamic.exe`. Paket tidak menyertakan .env asli maupun executable.

## Menjalankan pengujian

```bash
go test -race ./...
```
