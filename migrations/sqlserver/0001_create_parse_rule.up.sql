SET XACT_ABORT ON;
BEGIN TRANSACTION;

IF OBJECT_ID(N'dbo.parse_rule', N'U') IS NULL
BEGIN
    CREATE TABLE dbo.parse_rule
    (
        No               BIGINT IDENTITY(1,1) NOT NULL,
        Modul            NVARCHAR(100) NOT NULL CONSTRAINT DF_parse_rule_modul DEFAULT (N''),
        SubModul         NVARCHAR(100) NOT NULL CONSTRAINT DF_parse_rule_submodul DEFAULT (N''),
        Entity           NVARCHAR(100) NOT NULL CONSTRAINT DF_parse_rule_entity DEFAULT (N''),
        rule_id          NVARCHAR(100) NOT NULL,
        has_header       BIT NOT NULL CONSTRAINT DF_parse_rule_has_header DEFAULT (0),
        delimiter        NVARCHAR(20) NOT NULL,
        body_prefix      NVARCHAR(100) NULL,
        data_start_index INT NOT NULL CONSTRAINT DF_parse_rule_data_start_index DEFAULT (0),
        is_active        BIT NOT NULL CONSTRAINT DF_parse_rule_is_active DEFAULT (1),
        created_at       DATETIME2(3) NOT NULL CONSTRAINT DF_parse_rule_created_at DEFAULT (SYSUTCDATETIME()),
        updated_at       DATETIME2(3) NOT NULL CONSTRAINT DF_parse_rule_updated_at DEFAULT (SYSUTCDATETIME()),

        CONSTRAINT PK_parse_rule PRIMARY KEY (rule_id),
        CONSTRAINT CK_parse_rule_data_start_index CHECK (data_start_index >= 0),
        CONSTRAINT CK_parse_rule_delimiter CHECK (DATALENGTH(delimiter) > 0)
    );
END;

COMMIT TRANSACTION;
