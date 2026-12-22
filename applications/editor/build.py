from builds import controller, service


def images(app):
    return {
        "permission": controller(app, "controller"),
        "editor": service(app, "applications/core/definitions", "configuration/editor", "integrations/gitaccess"),
    }
