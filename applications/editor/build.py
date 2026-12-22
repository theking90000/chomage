from builds import INSTANCE_PACKAGES, controller, service


def images(app):
    return {
        "permission": controller(app, "controller"),
        "editor": service(app, "applications/core/definitions", *INSTANCE_PACKAGES, "integrations/gitaccess"),
    }
