FROM docker.io/library/python:3.12-alpine@sha256:3ed2b2d6f92e4b4fce1ae0ea0e6759f05799626387ec288962e947565ab7d3dc
WORKDIR /srv/app
COPY . .
RUN python -m compileall -q .
ENTRYPOINT ["python"]
CMD ["server.py"]
