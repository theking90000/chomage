from builds import INSTANCE_PACKAGES, service


def images(app):
    return {
        "updater": service(app, "applications/core/definitions", *INSTANCE_PACKAGES, "integrations/flux/release",
                           "integrations/flux/resources", "integrations/flux/source", "integrations/kubernetes"),
    }
