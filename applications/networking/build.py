from builds import controller


def images(app):
    return {"network": controller(app, "operator")}
