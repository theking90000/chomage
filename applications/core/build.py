from builds import INSTANCE_PACKAGES, controller


def images(app):
    return {
        "operator": controller(app, "operator", "applications/core/definitions"),
        "access": controller(app, "access", *INSTANCE_PACKAGES, "applications/core/definitions",
                             "integrations/flux/resources", "integrations/kubernetes"),
    }
