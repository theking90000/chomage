from builds import service


def images(app):
    return {
        "updater": service(app, "applications/core/definitions", "configuration/editor", "integrations/flux/release",
                           "integrations/flux/resources", "integrations/flux/source", "integrations/kubernetes"),
    }
