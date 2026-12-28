env "local" {
  src = "file://internal/database/schema.sql"
  dev = "sqlite://file?mode=memory"
  migration {
    dir = "file://internal/database/migrations"
  }
  format {
    migrate {
      diff = "{{ sql . \"  \" }}"
    }
  }
}
