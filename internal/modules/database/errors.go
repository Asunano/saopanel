package database

// Stable error codes. The UI and the AI branch on these; messages are
// human-facing and may change.
const (
	CodeNoStore               = "database_store_unavailable"
	CodeNotFound              = "database_not_found"
	CodeDatabaseNotFound      = "database_catalog_not_found"
	CodeServerNotFound        = "database_server_not_found"
	CodeServerConflict        = "database_server_conflict"
	CodeServerManaged         = "database_server_managed"
	CodeServerBound           = "database_server_bound"
	CodeServerAdoptInvalid    = "database_server_adopt_invalid"
	CodeServerMode            = "database_server_mode_unsupported"
	CodeExists                = "database_exists"
	CodeEngine                = "database_engine_unsupported"
	CodeDSNInvalid            = "database_dsn_invalid"
	CodeSQLiteDisabled        = "database_sqlite_disabled"
	CodeAllowDirs             = "database_allow_dirs_invalid"
	CodePathInvalid           = "database_path_invalid"
	CodePathOutside           = "database_path_outside_allow_dirs"
	CodePathProtected         = "database_path_protected"
	CodePathChanged           = "database_path_changed"
	CodeNotRegular            = "database_not_regular_file"
	CodeUnreadable            = "database_unreadable"
	CodeUnreachable           = "database_unreachable"
	CodeAuthFailed            = "database_auth_failed"
	CodePermission            = "database_permission"
	CodeSecretMissing         = "database_secret_missing"
	CodeSecretCleanup         = "database_secret_cleanup"
	CodeAdminRequired         = "database_admin_required"
	CodeConfirmInvalid        = "database_confirm_invalid"
	CodeManagementDisabled    = "database_management_disabled"
	CodeManagementUnsupported = "database_management_unsupported"
	CodeLocalAdminUnavailable = "database_local_admin_unavailable"
	CodeJobsUnavailable       = "database_jobs_unavailable"
	CodeBackupNotFound        = "database_backup_not_found"
	CodeBackupInvalid         = "database_backup_invalid"
	CodeBackupExists          = "database_backup_exists"
	CodeBackupUnsupported     = "database_backup_unsupported"
	CodeBackupSubmit          = "database_backup_submit_failed"
	CodeSiteDumpFailed        = "database_site_dump_failed"
	CodeSiteRestoreFailed     = "database_site_restore_failed"
	CodeDropBackupFailed      = "database_drop_backup_failed"
	CodeDropBackupTimeout     = "database_drop_backup_timeout"
	CodeDropCanceled          = "database_drop_canceled"
	CodeTrashNotFound         = "database_trash_not_found"
	CodeTrashExpired          = "database_trash_expired"
	CodeApprovalRequired      = "database_approval_required"
	CodeImportInvalid         = "database_import_invalid"
	CodeImportTooLarge        = "database_import_too_large"
	CodeUserInvalid           = "database_user_invalid"
	CodeUserExists            = "database_user_exists"
	CodeUserNotFound          = "database_user_not_found"
	CodeUserProtected         = "database_user_protected"
	CodeGrantInvalid          = "database_grant_invalid"
	CodeGrantDatabaseRequired = "database_grant_database_required"
	CodeCatalogInvalid        = "database_catalog_invalid"
	CodePasswordInvalid       = "database_password_invalid"
	CodeReadOnly              = "database_read_only"
	CodeQueryDisabled         = "database_query_disabled"
	CodeQueryDenied           = "database_query_denied"
	CodeSQLTooLong            = "database_sql_too_long"
	CodeTimeout               = "database_timeout"
	CodeTableNotFound         = "database_table_not_found"
	CodeResultTooLarge        = "database_result_too_large"
	CodeBusy                  = "database_busy"
	CodeInternal              = "database_error"
)

// Error is a coded failure that the invoke dispatcher and HTTP mapper can
// recognise without importing a transport package.
type Error struct {
	CodeName string
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Code() string  { return e.CodeName }

func coded(code, msg string) error { return &Error{CodeName: code, Msg: msg} }
