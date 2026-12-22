from builds import controller


def images(app):
    return {
        "operator": controller(app, "operator", "applications/core/definitions"),
        "access": controller(app, "access", "applications/core/definitions",
                             "integrations/flux/resources", "integrations/kubernetes"),
    }
