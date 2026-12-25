package disk

import "syscall"

// ERROR_HANDLE_DISK_FULL, ERROR_DISK_FULL, ERROR_DISK_QUOTA_EXCEEDED
var fullErrors = []syscall.Errno{39, 112, 1295}
