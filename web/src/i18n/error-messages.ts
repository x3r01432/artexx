export const errorMessages = {
  "error.intelligence_response_invalid": [
    "The intelligence response is incomplete. Refresh to try again.",
    "The intelligence response is incomplete. Refresh to try again.",
  ],
  "error.backup_busy": ["A backup or restore is already in progress", "A backup or restore is already in progress"],
  "error.backup_active_tasks": [
    "Active or queued tasks are running. Pause them or wait for them to finish before downloading a backup.",
    "Active or queued tasks are running. Pause them or wait for them to finish before downloading a backup.",
  ],
  "error.backup_update_running": [
    "An update is in progress. The backup cannot be restored now.",
    "An update is in progress. The backup cannot be restored now.",
  ],
  "error.backup_invalid": ["Invalid backup package: {{message}}", "Invalid backup package: {{message}}"],
  "error.demo_backup_disabled": [
    "Backup and restore are not available in the demo. Use them in a deployed instance.",
    "Backup and restore are not available in the demo. Use them in a deployed instance.",
  ],
  "error.basic_auth_required": ["Complete HTTP Basic Auth verification first", "Complete HTTP Basic Auth verification first"],
  "error.auth_session_failed": ["Unable to create an authentication session", "Unable to create an authentication session"],
  "error.basic_auth_username_invalid": [
    "The Basic Auth username is required, must not exceed 128 bytes, and cannot contain colons or control characters",
    "The Basic Auth username is required, must not exceed 128 bytes, and cannot contain colons or control characters",
  ],
  "error.basic_auth_password_required": ["Set a Basic Auth password first", "Set a Basic Auth password first"],
  "error.basic_auth_save_failed": ["Could not save Basic Auth settings. Try again.", "Could not save Basic Auth settings. Try again."],
  "error.unauthorized": ["Unauthorized", "Unauthorized"],
  "error.token_expired": ["Your sign-in token is invalid or expired", "Your sign-in token is invalid or expired"],
  "error.data_unavailable": [
    "The data source is temporarily unavailable. Try again later.",
    "The data source is temporarily unavailable. Try again later.",
  ],
  "error.password_already_set": ["A password has already been set", "A password has already been set"],
  "error.password_required": ["Password is required", "Password is required"],
  "error.password_too_short": ["Password must contain at least {{min}} characters", "Password must contain at least {{min}} characters"],
  "error.password_too_long": ["Password must not exceed {{max}} bytes", "Password must not exceed {{max}} bytes"],
  "error.password_hash_failed": ["Unable to secure the password", "Unable to secure the password"],
  "error.save_failed": ["Unable to save changes", "Unable to save changes"],
  "error.token_failed": ["Unable to create a sign-in token", "Unable to create a sign-in token"],
  "error.invalid_request": ["Invalid request format", "Invalid request format"],
  "error.new_password_required": ["New password is required", "New password is required"],
  "error.password_not_initialized": ["Set up a password first", "Set up a password first"],
  "error.current_password_incorrect": ["The current password is incorrect", "The current password is incorrect"],
  "error.invalid_credentials": ["Incorrect username or password", "Incorrect username or password"],
  "error.proxy_pool_no_available_nodes": [
    "No available nodes in the proxy pool. Add and enable a node in Proxy Settings first.",
    "No available nodes in the proxy pool. Add and enable a node in Proxy Settings first.",
  ],
  "error.proxy_route_invalid_mode": [
    "Invalid proxy mode. Must be inherit, direct, pool, or proxy.",
    "Invalid proxy mode. Must be inherit, direct, pool, or proxy.",
  ],
  "error.proxy_pool_node_not_found": [
    "Proxy pool node not found: {{id}}",
    "Proxy pool node not found: {{id}}",
  ],
  "error.proxy_route_invalid_target": [
    "Invalid container route target (scope must be task or session).",
    "Invalid container route target (scope must be task or session).",
  ],
  "error.proxy_route_invalid_url": [
    "Invalid proxy URL: {{detail}}",
    "Invalid proxy URL: {{detail}}",
  ],
  "update.available": ["Update available", "Update available"],
  "update.hint": ["Version {{version}} is available. Click to update.", "Version {{version}} is available. Click to update."],
} satisfies Record<string, readonly [string, string]>;
