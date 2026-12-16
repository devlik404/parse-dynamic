# Parser Engine

Service membaca file langsung dari MinIO sebagai stream, memprosesnya per baris berdasarkan rule aktif di SQL Server, lalu menyimpan hasilnya ke tabel dan database target dari request.

File tidak diunduh ke filesystem lokal dan tidak dimuat seluruhnya ke memory.

## Konfigurasi

```env
MODE=http
HTTP_PORT=8080

MINIO_BASE_URL=http://minio:9000
MINIO_BUCKET_NAME=incoming-files
MINIO_CONNECT_TIMEOUT=30s
FILE_PROCESSING_MAX_LINE_BYTES=10485760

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

## Menjalankan pengujian

```bash
go test -race ./...
```
