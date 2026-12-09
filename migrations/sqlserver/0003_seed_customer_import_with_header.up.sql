SET XACT_ABORT ON;
BEGIN TRANSACTION;

MERGE dbo.parse_rule AS target
USING
(
    SELECT
        N'CUSTOMER_IMPORT_WITH_HEADER' AS rule_id,
        CAST(1 AS BIT)                 AS has_header,
        N'|'                           AS delimiter,
        N'DTL'                         AS body_prefix,
        1                              AS data_start_index,
        CAST(1 AS BIT)                 AS is_active
) AS source
ON target.rule_id = source.rule_id
WHEN MATCHED THEN
    UPDATE SET
        has_header       = source.has_header,
        delimiter        = source.delimiter,
        body_prefix      = source.body_prefix,
        data_start_index = source.data_start_index,
        is_active        = source.is_active,
        updated_at       = SYSUTCDATETIME()
WHEN NOT MATCHED THEN
    INSERT
    (
        rule_id,
        has_header,
        delimiter,
        body_prefix,
        data_start_index,
        is_active
    )
    VALUES
    (
        source.rule_id,
        source.has_header,
        source.delimiter,
        source.body_prefix,
        source.data_start_index,
        source.is_active
    );

COMMIT TRANSACTION;
