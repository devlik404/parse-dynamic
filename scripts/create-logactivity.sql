-- Instalasi satu kali. Pilih database LogActivity sebelum menjalankan batch ini.
-- Instalasi tidak membuat aktivitas. Contoh EXEC ada di SOP-DEPLOY-ROLLBACK.md.
CREATE PROCEDURE dbo.usp_ParseDynamic_CreateAltoActivity
    @SubModul nvarchar(100),
    @Entity nvarchar(100),
    @DataDate date = NULL,
    @Simpan bit = 0
AS
BEGIN
SET NOCOUNT ON;
DECLARE @Modul nvarchar(100) = N'ATMAlto';
SET @DataDate = COALESCE(@DataDate, CONVERT(date, GETDATE()));

-- Pilihan SubModul sesuai contoh. Tanggal FTP dan parsing dapat berbeda.
-- Bilateral Netting Antar Bank             GetFTPAlto 20261111 | ParseAlto 20261112
-- Settlement Claim                         GetFTPAlto 20261214 | ParseAlto 20261214
-- Settlement Claim GF                      GetFTPAlto 20261214 | ParseAlto 20261214
-- Transfer - Issuer Alto - Beneficiary BRI                       ParseAlto 20261111
-- Alto Rekapitulasi                        GetFTPAlto 20261221 | ParseAlto 20261221

IF @@TRANCOUNT <> 0 OR (2 & @@OPTIONS) = 2
BEGIN
    PRINT N'Gunakan sesi baru dengan autocommit aktif dan tanpa transaksi terbuka.';
    RETURN;
END;
SET XACT_ABORT ON;

IF @Entity IS NULL OR @Entity NOT IN (N'GetFTPAlto', N'ParseAlto')
   OR NULLIF(LTRIM(RTRIM(@SubModul)), N'') IS NULL OR @DataDate IS NULL
   OR @Simpan IS NULL
    THROW 51000, N'Periksa Entity, SubModul, DataDate dan Simpan.', 1;

DECLARE @Description nvarchar(200) =
    CASE WHEN @Entity = N'GetFTPAlto' THEN N'Get file FTP Report Alto'
         ELSE N'Parse file report Alto' END
    + CASE @SubModul
        WHEN N'Settlement Claim GF' THEN N' Settlement Claim GF'
        WHEN N'Alto Rekapitulasi' THEN N' Rekapitulasi'
        ELSE N'' END;

SELECT @Modul AS Modul, @SubModul AS SubModul, @Entity AS Entity,
       1 AS DataDateDesc, @DataDate AS DataDate,
       CONVERT(char(8), @DataDate, 112) AS DataDateString,
       NULL AS StartDate, NULL AS EndDate, NULL AS TotalData, NULL AS FlagDone,
       NULL AS Note, @Description AS [Description], NULL AS DaysCutOff;

SELECT [No], Modul, SubModul, Entity, DataDate, FlagDone, [Description]
FROM LogActivity.dbo.LogActivity
WHERE Modul = @Modul AND SubModul = @SubModul
  AND DataDate >= @DataDate AND DataDate < DATEADD(day, 1, @DataDate)
ORDER BY [No];

IF @Entity = N'ParseAlto'
BEGIN
    SELECT p.ID, p.LocalPath, p.Filename, p.TableDestination, p.IsFixedCol,
           DATEADD(day, COALESCE(p.LogActivityFilenameDateAdd, 0), @DataDate) AS FileDate,
           r.rule_id, r.has_header, r.delimiter, r.body_prefix, r.data_start_index
    INTO #ParseJobPreview
    FROM DataSourceDistributor.dbo.ParamParseFile AS p
    JOIN ATMAlto.dbo.parse_rule AS r
      ON r.Modul = p.LogActivityModul AND r.SubModul = p.LogActivitySubModul
     AND r.Entity = p.LogActivityEntity
    WHERE p.LogActivityModul = @Modul AND p.LogActivitySubModul = @SubModul
      AND p.LogActivityEntity = @Entity AND p.isActive = 1 AND r.is_active = 1;

    SELECT @Modul AS Modul, @SubModul AS SubModul, @Entity AS Entity,
           @DataDate AS DataDate, * FROM #ParseJobPreview;
    DECLARE @Valid bit = 0;
    IF (SELECT COUNT(*) FROM #ParseJobPreview) = 1
       AND EXISTS (SELECT 1 FROM #ParseJobPreview
                   WHERE COALESCE(IsFixedCol, 0) = 0)
        SET @Valid = 1;
    DROP TABLE #ParseJobPreview;
    IF @Valid = 0
        THROW 51001, N'Periksa pasangan parameter aktif dan IsFixedCol.', 1;
END;

IF @Simpan = 0
BEGIN
    PRINT N'Pratinjau selesai. Tidak ada aktivitas yang dibuat.';
    RETURN;
END;

DECLARE @Baru TABLE (ActivityNo bigint);
BEGIN TRY
    BEGIN TRANSACTION;
    IF EXISTS (
        SELECT 1 FROM LogActivity.dbo.LogActivity WITH (UPDLOCK, HOLDLOCK)
        WHERE Modul = @Modul AND SubModul = @SubModul AND Entity = @Entity
          AND DataDate >= @DataDate AND DataDate < DATEADD(day, 1, @DataDate)
    )
        THROW 51002, N'Aktivitas tanggal ini sudah ada. Periksa status dan data tujuan.', 1;

    INSERT INTO LogActivity.dbo.LogActivity
        (Modul, SubModul, Entity, DataDateDesc, DataDate, DataDateString,
         StartDate, EndDate, TotalData, FlagDone, Note, [Description], DaysCutOff)
    OUTPUT INSERTED.[No] INTO @Baru (ActivityNo)
    VALUES
        (@Modul, @SubModul, @Entity, 1, @DataDate, CONVERT(char(8), @DataDate, 112),
         NULL, NULL, NULL, NULL, NULL, @Description, NULL);
    COMMIT TRANSACTION;
    SELECT ActivityNo, @SubModul AS SubModul, @Entity AS Entity, @DataDate AS DataDate FROM @Baru;
END TRY
BEGIN CATCH
    IF XACT_STATE() <> 0 ROLLBACK TRANSACTION;
    THROW;
END CATCH;
END;
