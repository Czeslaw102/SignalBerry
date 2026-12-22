#include <stdbool.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <bb/pim/unified/unified_data_source.h>

#define HUB_ACCOUNT_ID 0x53425259LL
#define HUB_MIME "application/vnd.signalberry.chat"
#define HUB_CALL_MIME "application/vnd.signalberry.call"
#define HUB_TARGET "org.signalberry.client.service"

/* The UDS account and item setup follows HyperBerry's engine/hub_qnx.go. */
static void register_action(uds_context_t hub, const char *name, const char *title,
                            const char *icon, unsigned int mask) {
    uds_item_action_data_t *action = uds_item_action_data_create();
    if (!action) {
        printf("action mask=%u allocation failed\n", mask);
        return;
    }
    uds_item_action_data_set_action(action, name);
    uds_item_action_data_set_target(action, HUB_TARGET);
    uds_item_action_data_set_type(action, "service");
    uds_item_action_data_set_title(action, title);
    uds_item_action_data_set_image_source(action, icon);
    uds_item_action_data_set_mime_type(action, HUB_MIME);
    uds_item_action_data_set_placement(action, UDS_PLACEMENT_DEFAULT);
    uds_item_action_data_set_context_mask(action, mask);
    int rc = uds_update_item_context_action(hub, HUB_ACCOUNT_ID, action);
    if (rc != 0)
        rc = uds_register_item_context_action(hub, HUB_ACCOUNT_ID, action);
    if (rc != 0)
        printf("action mask=%u error=%d\n", mask, rc);
    uds_item_action_data_destroy(action);
}

static int ensure_account(uds_context_t hub, bool fresh) {
    uds_account_data_t *account = uds_account_data_create();
    if (!account)
        return -1;
    uds_account_data_set_id(account, HUB_ACCOUNT_ID);
    uds_account_data_set_name(account, "SignalBerry");
    uds_account_data_set_description(account, "Signal");
    uds_account_data_set_icon(account, "hub_account.png");
    uds_account_data_set_target_name(account, HUB_TARGET);
    uds_account_data_set_supports_compose(account, false);
    uds_account_data_set_type(account, UDS_ACCOUNT_TYPE_IM);
    int rc = uds_account_added(hub, account);
    if (rc != 0)
        rc = uds_account_updated(hub, account);
    uds_account_data_destroy(account);
    // An existing account can refuse updates and still accept item and action writes.
    return fresh ? rc : 0;
}

static bool read_line(char *out, int size) {
    if (!fgets(out, size, stdin))
        return false;
    char *end = strchr(out, '\n');
    if (!end)
        return false;
    *end = '\0';
    return true;
}

static int write_item(uds_context_t hub, bool add, char **args) {
    char source[128], title[270], body[660];
    if (!read_line(source, sizeof(source)) || !read_line(title, sizeof(title)) ||
        !read_line(body, sizeof(body)))
        return -1;
    uds_inbox_item_data_t *item = uds_inbox_item_data_create();
    if (!item)
        return -1;
    int unread = atoi(args[4]);
    uds_inbox_item_data_set_account_id(item, HUB_ACCOUNT_ID);
    uds_inbox_item_data_set_source_id(item, (uds_source_key_t)source);
    uds_inbox_item_data_set_user_data(item, source);
    const bool ringing = strncmp(source, "signalberry_call_", sizeof("signalberry_call_") - 1) == 0 &&
        strstr(source, ".missed.") == NULL;
    uds_inbox_item_data_set_mime_type(item, ringing ? HUB_CALL_MIME : HUB_MIME);
    uds_inbox_item_data_set_name(item, title);
    uds_inbox_item_data_set_description(item, body);
    uds_inbox_item_data_set_icon(item, unread > 0 ? "hub_unread.png" : "hub_read.png");
    uds_inbox_item_data_set_unread_count(item, unread);
    uds_inbox_item_data_set_total_count(item, unread > 0 ? unread : 1);
    uds_inbox_item_data_set_timestamp(item, strtoll(args[3], NULL, 10));
    uds_inbox_item_data_set_context_state(item, unread > 0 ? 1 : 2);
    uds_inbox_item_data_set_notification_state(item, unread > 0 && strcmp(args[5], "true") == 0);

    int rc = add ? uds_item_added(hub, item) : uds_item_updated(hub, item);
    if (rc != 0)
        rc = add ? uds_item_updated(hub, item) : uds_item_added(hub, item);
    uds_inbox_item_data_destroy(item);
    return rc;
}

int main(int argc, char **argv) {
    if (argc != 8)
        return EXIT_FAILURE;
    bool registration = strcmp(argv[1], "register") == 0;
    bool removal = strcmp(argv[1], "remove") == 0;
    const char *stage = "init";
    uds_context_t hub = NULL;
    int rc = uds_init(&hub, false);
    if (rc == 0) {
        stage = "register";
        rc = uds_register_client(hub, "signalberry_hub", "", argv[2]);
    }
    if (rc == 0) {
        bool fresh = uds_get_service_status(hub) == UDS_REGISTRATION_NEW;
        if (registration || (fresh && !removal)) {
            stage = "account";
            rc = ensure_account(hub, fresh);
        }
        if (rc == 0 && (registration || (fresh && !removal))) {
            register_action(hub, "org.signalberry.client.MARKREAD", argv[6], "markread_action.png", 1);
            register_action(hub, "org.signalberry.client.MARKUNREAD", argv[7], "markunread_action.png", 2);
        }
        if (rc == 0 && registration) {
            char source[128];
            const char *prefix = "signalberry_chat_";
            size_t prefix_len = strlen(prefix);
            if (read_line(source, sizeof(source)) && strlen(source) == prefix_len + 36 + 5 &&
                strncmp(source, prefix, prefix_len) == 0 && strcmp(source + prefix_len + 36, "_test") == 0)
                uds_item_removed(hub, HUB_ACCOUNT_ID, (uds_source_key_t)source);
        }
        if (rc == 0 && removal) {
            char source[128];
            stage = "remove";
            rc = read_line(source, sizeof(source)) ?
                uds_item_removed(hub, HUB_ACCOUNT_ID, (uds_source_key_t)source) : -1;
            if (rc == UDS_ERROR_INVALID_ITEM || rc == ENOENT || (fresh && rc == UDS_ERROR_FAILED))
                rc = 0;
        }
        if (rc == 0 && !registration && !removal) {
            stage = "item";
            rc = write_item(hub, fresh || strcmp(argv[1], "add") == 0, argv);
        }
    }
    if (hub)
        uds_close(&hub);
    if (rc != 0)
        printf("%s %d\n", stage, rc);
    return rc == 0 ? EXIT_SUCCESS : EXIT_FAILURE;
}
